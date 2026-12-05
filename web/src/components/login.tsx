import { DatabaseIcon, ShieldCheckIcon, SignInIcon, UsersThreeIcon } from '@phosphor-icons/react'

import { useState } from 'react'

import { useLocation, useNavigate, useSearchParams } from 'react-router-dom'
import { api, queryClient, setCSRF } from '@/lib/api'
import { routes } from '@/lib/routes'
import type { Session } from '@/lib/types'
import { clearPublicCredentials, useRequestController } from '@/components/public-connection-fields'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Tabs, TabsList, TabsTrigger, TabsContent } from '@/components/ui/tabs'
import { ErrorNotice } from '@/components/common'
import { InterfacePreferences } from '@/components/interface-preferences'
import { AboutDialog } from '@/components/about-dialog'

export function Login() {
  const [search, setSearch] = useSearchParams()
  const role = search.get('role') === 'administrator' ? 'administrator' : 'trusted'
  return (
    <main className="grid min-h-dvh place-items-center pt-[calc(4rem+var(--safe-top))] pb-[calc(4rem+var(--safe-bottom))] pl-[calc(1.5rem+var(--safe-left))] pr-[calc(1.5rem+var(--safe-right))]">
      <div className="fixed top-[calc(1rem+var(--safe-top))] right-[calc(1rem+var(--safe-right))] z-(--layer-header-actions) flex items-center gap-2">
        <AboutDialog />
        <InterfacePreferences />
      </div>
      <section className="w-full max-w-sm space-y-8">
        <div className="flex items-center gap-3">
          <DatabaseIcon size={28} className="shrink-0 text-primary" aria-hidden="true" />
          <h1 className="font-semibold tracking-tight">AIOSources</h1>
        </div>
        <Tabs
          value={role}
          onValueChange={(value) =>
            setSearch(value === 'administrator' ? { role: value } : {}, { replace: true })
          }
        >
          <TabsList aria-label="Login">
            <TabsTrigger value="trusted">
              <UsersThreeIcon aria-hidden="true" />
              Trusted user
            </TabsTrigger>
            <TabsTrigger value="administrator">
              <ShieldCheckIcon aria-hidden="true" />
              Administrator
            </TabsTrigger>
          </TabsList>
          <TabsContent value={role} className="pt-5">
            <LoginForm key={role} trusted={role === 'trusted'} />
          </TabsContent>
        </Tabs>
      </section>
    </main>
  )
}

function LoginForm({ trusted }: { trusted: boolean }) {
  const navigate = useNavigate()
  const location = useLocation()
  const [password, setPassword] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const request = useRequestController()
  async function signIn(form: HTMLFormElement) {
    if (pending) return
    const credentials = new FormData(form)
    setPending(true)
    setError(null)
    const controller = new AbortController()
    request.current = controller
    try {
      // Credentials never enter a query/mutation cache or browser storage.
      const value = await api<Session>(trusted ? '/trusted/login' : '/login', {
        method: 'POST',
        body: JSON.stringify({
          password: String(credentials.get('password') ?? ''),
          ...(trusted ? { email: String(credentials.get('email') ?? '').trim() } : {}),
        }),
        signal: controller.signal,
      })
      if (controller.signal.aborted) return
      setPassword('')
      await queryClient.cancelQueries()
      queryClient.removeQueries({ predicate: (query) => query.queryKey[0] !== 'session' })
      queryClient.getMutationCache().clear()
      setCSRF(value.csrf_token)
      queryClient.setQueryData(['session'], value)
      const query = new URLSearchParams(location.search)
      query.delete('role')
      const safePathname =
        /^\/(?!\/)/.test(location.pathname) && !/(?:^|\/)\.\.?(?:\/|$)/.test(location.pathname)
      const returnTo =
        safePathname &&
        !['/login', '/user-login', '/'].includes(location.pathname) &&
        !/^\/(public|trusted)(\/|$)/.test(location.pathname)
          ? location.pathname + (query.size ? '?' + query.toString() : '') + location.hash
          : routes.sources.indexers.torrents.statistics
      const trustedReturnTo =
        safePathname &&
        (location.pathname === '/trusted' || location.pathname.startsWith('/trusted/'))
          ? location.pathname + (query.size ? '?' + query.toString() : '') + location.hash
          : routes.trusted.base
      navigate(trusted ? trustedReturnTo : returnTo, { replace: true })
    } catch (caught) {
      if (!controller.signal.aborted) setError(caught)
    } finally {
      credentials.delete('password')
      clearPublicCredentials(form)
      if (!controller.signal.aborted) {
        setPassword('')
        setPending(false)
      }
    }
  }

  return (
    <form
      className="space-y-5"
      onSubmit={(event) => {
        event.preventDefault()
        void signIn(event.currentTarget)
      }}
    >
      {trusted && (
        <div className="field">
          <Label htmlFor="login-email">Email</Label>
          <Input
            id="login-email"
            name="email"
            type="email"
            autoComplete="username"
            required
            autoFocus
            disabled={pending}
            maxLength={254}
          />
        </div>
      )}
      <div className="field">
        <Label htmlFor="password">{trusted ? 'Password' : 'Administrator password'}</Label>
        <Input
          id="password"
          name="password"
          type="password"
          revealLabel={trusted ? 'password' : 'administrator password'}
          autoComplete="current-password"
          autoFocus={!trusted}
          required
          value={password}
          disabled={pending}
          onChange={(event) => setPassword(event.target.value)}
        />
      </div>
      <ErrorNotice error={error} />
      <Button className="w-full" disabled={pending} type="submit">
        <SignInIcon aria-hidden="true" />
        {pending ? 'Signing in…' : 'Sign in'}
      </Button>
    </form>
  )
}
