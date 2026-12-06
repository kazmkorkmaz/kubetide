import { BrowserRouter, Routes, Route, Navigate } from 'react-router-dom'
import { useAuthStore } from './stores/auth'
import { LoginPage } from './pages/LoginPage'
import { HomePage } from './pages/HomePage'
import { ClustersPage } from './pages/ClustersPage'
import { ClusterDetailPage } from './pages/ClusterDetailPage'
import { UpgradesPage } from './pages/UpgradesPage'
import { UpgradeDetailPage } from './pages/UpgradeDetailPage'
import { PlannerPage } from './pages/PlannerPage'
import { BundlePage } from './pages/BundlePage'
import { RegistriesPage } from './pages/RegistriesPage'
import { BatchesPage } from './pages/BatchesPage'
import { BatchNewPage } from './pages/BatchNewPage'
import { BatchDetailPage } from './pages/BatchDetailPage'
import { IntelligencePage } from './pages/IntelligencePage'
import { AuditPage } from './pages/AuditPage'
import { SettingsPage } from './pages/SettingsPage'
import { NotificationsPage } from './pages/NotificationsPage'
import { useIsAdmin } from './stores/auth'

function RequireAuth({ children }: { children: React.ReactNode }) {
  const token = useAuthStore((s) => s.token)
  if (!token) return <Navigate to="/login" replace />
  return <>{children}</>
}

function RequireAdmin({ children }: { children: React.ReactNode }) {
  const isAdmin = useIsAdmin()
  return <RequireAuth>{isAdmin ? children : <Navigate to="/" replace />}</RequireAuth>
}

export default function App() {
  return (
    <BrowserRouter>
      <Routes>
        <Route path="/login" element={<LoginPage />} />
        <Route path="/" element={<RequireAuth><HomePage /></RequireAuth>} />
        <Route
          path="/clusters"
          element={<RequireAuth><ClustersPage /></RequireAuth>}
        />
        <Route
          path="/clusters/:id"
          element={<RequireAuth><ClusterDetailPage /></RequireAuth>}
        />
        <Route
          path="/upgrades"
          element={<RequireAuth><UpgradesPage /></RequireAuth>}
        />
        <Route
          path="/upgrades/:id"
          element={<RequireAuth><UpgradeDetailPage /></RequireAuth>}
        />
        <Route path="/batches" element={<RequireAuth><BatchesPage /></RequireAuth>} />
        <Route path="/batches/new" element={<RequireAuth><BatchNewPage /></RequireAuth>} />
        <Route path="/batches/:id" element={<RequireAuth><BatchDetailPage /></RequireAuth>} />
        <Route path="/intelligence" element={<RequireAuth><IntelligencePage /></RequireAuth>} />
        <Route path="/audit" element={<RequireAdmin><AuditPage /></RequireAdmin>} />
        <Route path="/notifications" element={<RequireAdmin><NotificationsPage /></RequireAdmin>} />
        <Route path="/settings" element={<RequireAdmin><SettingsPage /></RequireAdmin>} />
        <Route
          path="/planner"
          element={<RequireAuth><PlannerPage /></RequireAuth>}
        />
        <Route
          path="/bundle"
          element={<RequireAuth><BundlePage /></RequireAuth>}
        />
        <Route
          path="/registries"
          element={<RequireAuth><RegistriesPage /></RequireAuth>}
        />
      </Routes>
    </BrowserRouter>
  )
}
