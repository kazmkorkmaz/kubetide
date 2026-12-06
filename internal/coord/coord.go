// Package coord lets several Kubetide replicas share the work: it keeps a heartbeat per
// replica in the database, hands out leases for singleton tasks (the batch runner), and
// splits the cluster inventory between live replicas with rendezvous hashing.
package coord

import (
	"context"
	"fmt"
	"hash/fnv"
	"log"
	"net"
	"os"
	"sync"
	"time"

	"github.com/kubetide/kubetide/internal/store"
)

const (
	heartbeatEvery = 10 * time.Second
	replicaTimeout = 30 * time.Second // a replica without heartbeat for this long is gone
)

type Coordinator struct {
	store *store.Store
	ID    string
	Addr  string
	// Shard is true when replicas share an inventory cache; each cluster is then refreshed
	// by exactly one replica. Without a shared cache every replica refreshes everything.
	Shard bool

	mu   sync.RWMutex
	live []string
}

// New identifies this replica. REPLICA_ID / REPLICA_ADDR override the defaults
// (hostname, and http://<first private IP>:<port>).
func New(s *store.Store, port string, shard bool) *Coordinator {
	id := os.Getenv("REPLICA_ID")
	if id == "" {
		id, _ = os.Hostname()
	}
	addr := os.Getenv("REPLICA_ADDR")
	if addr == "" {
		addr = fmt.Sprintf("http://%s:%s", localIP(), port)
	}
	return &Coordinator{store: s, ID: id, Addr: addr, Shard: shard, live: []string{id}}
}

func localIP() string {
	if ip := os.Getenv("POD_IP"); ip != "" {
		return ip
	}
	addrs, err := net.InterfaceAddrs()
	if err == nil {
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && n.IP.To4() != nil {
				return n.IP.String()
			}
		}
	}
	return "127.0.0.1"
}

// Run heartbeats until ctx ends, then removes this replica so others take over at once.
func (c *Coordinator) Run(ctx context.Context) {
	c.beat()
	t := time.NewTicker(heartbeatEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			_ = c.store.DeleteReplica(c.ID)
			return
		case <-t.C:
			c.beat()
		}
	}
}

func (c *Coordinator) beat() {
	r := &store.Replica{ID: c.ID, Addr: c.Addr, StartedAt: time.Now()}
	if err := c.store.HeartbeatReplica(r); err != nil {
		log.Printf("coord: heartbeat: %v", err)
		return
	}
	rs, err := c.store.LiveReplicas(replicaTimeout)
	if err != nil {
		return
	}
	ids := make([]string, 0, len(rs))
	for _, r := range rs {
		ids = append(ids, r.ID)
	}
	if len(ids) == 0 {
		ids = []string{c.ID}
	}
	c.mu.Lock()
	c.live = ids
	c.mu.Unlock()
}

// Live returns the IDs of replicas with a recent heartbeat.
func (c *Coordinator) Live() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]string(nil), c.live...)
}

// Owner returns the replica responsible for refreshing a cluster (rendezvous hashing: when
// a replica joins or leaves only its share of clusters moves).
func (c *Coordinator) Owner(clusterID string) string {
	if !c.Shard {
		return c.ID
	}
	return Rendezvous(clusterID, c.Live())
}

func (c *Coordinator) Owns(clusterID string) bool { return c.Owner(clusterID) == c.ID }

func Rendezvous(key string, nodes []string) string {
	var best string
	var bestScore uint64
	for _, n := range nodes {
		h := fnv.New64a()
		_, _ = h.Write([]byte(key + "/" + n))
		if s := mix64(h.Sum64()); best == "" || s > bestScore {
			best, bestScore = n, s
		}
	}
	return best
}

// Leader reports whether this replica holds (or just took) the named lease.
func (c *Coordinator) Leader(name string, ttl time.Duration) bool {
	return c.store.TryLease(name, c.ID, ttl)
}

// ReplicaAddr is the internal base URL of another replica.
func (c *Coordinator) ReplicaAddr(id string) (string, error) {
	r, err := c.store.GetReplica(id)
	if err != nil {
		return "", fmt.Errorf("replica %s unknown", id)
	}
	if time.Since(r.LastSeen) > replicaTimeout {
		return "", fmt.Errorf("replica %s is not alive", id)
	}
	return r.Addr, nil
}

// mix64 is the splitmix64 finalizer: spreads every input bit over the whole score.
func mix64(z uint64) uint64 {
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}
