import { create } from 'zustand'
import { persist } from 'zustand/middleware'

export type Role = 'admin' | 'readonly'

export interface SessionUser {
  username: string
  name?: string
  email?: string
  role: Role
  source?: 'local' | 'ldap' | 'oidc'
}

interface AuthState {
  token: string | null
  username: string | null
  user: SessionUser | null
  setAuth: (token: string, user: SessionUser) => void
  logout: () => void
}

export const useAuthStore = create<AuthState>()(
  persist(
    (set) => ({
      token: null,
      username: null,
      user: null,
      setAuth: (token, user) => {
        localStorage.setItem('token', token)
        set({ token, username: user.username, user })
      },
      logout: () => {
        localStorage.removeItem('token')
        set({ token: null, username: null, user: null })
      },
    }),
    { name: 'kubetide-auth', partialize: (s) => ({ token: s.token, username: s.username, user: s.user }) }
  )
)

/** Admins change things; read-only users only look. The API enforces it either way. */
export const useIsAdmin = () => useAuthStore((s) => (s.user?.role ?? 'admin') === 'admin')
