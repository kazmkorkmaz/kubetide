// Command agent runs inside a cluster that Kubetide cannot reach directly. It connects out
// to Kubetide and executes Kubernetes API requests sent through that connection, using its
// own service account.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/kubetide/kubetide/internal/tunnel"
	"k8s.io/client-go/rest"
)

var version = "dev"

func main() {
	server, clusterID, token := os.Getenv("KUBETIDE_URL"), os.Getenv("KUBETIDE_CLUSTER_ID"), os.Getenv("KUBETIDE_TOKEN")
	if server == "" || clusterID == "" || token == "" {
		log.Fatal("KUBETIDE_URL, KUBETIDE_CLUSTER_ID and KUBETIDE_TOKEN are required")
	}
	cfg, err := rest.InClusterConfig()
	if err != nil {
		log.Fatalf("in-cluster config: %v", err)
	}
	rt, err := rest.TransportFor(cfg)
	if err != nil {
		log.Fatalf("api transport: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("kubetide agent %s: cluster %s, server %s, api %s", version, clusterID, server, cfg.Host)
	(&tunnel.Agent{
		ServerURL: server, ClusterID: clusterID, Token: token, Version: version,
		APIHost: cfg.Host, Transport: rt,
	}).Run(ctx)
}
