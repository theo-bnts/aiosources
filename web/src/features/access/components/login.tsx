import { QUERY_KEYS } from '@/lib/query-keys'
import { ShieldCheckIcon, SignInIcon, UsersThreeIcon } from '@phosphor-icons/react'

import { useState } from 'react'

import { useLocation, useNavigate } from 'react-router-dom'
import { api, queryClient, setCSRF } from '@/lib/api'
import { routes } from '@/app/navigation/routes'
import type { Session } from '@/lib/types'
import { clearPublicCredentials } from '@/features/connections/lib/public-credentials'
import { useRequestController } from '@/lib/use-request-controller'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Tabs, TabsList, TabsTrigger, TabsContent } from '@/components/ui/tabs'
import { ErrorNotice } from '@/components/common'

export function Login() {
  const location = useLocation()
  const navigate = useNavigate()
  const search = new URLSearchParams(location.search)
  const role = search.get('role') === 'administrator' ? 'administrator' : 'trusted'
  return (
    <div className="grid min-h-[calc(100dvh-5.5rem-var(--safe-top)-var(--safe-bottom))] place-items-center px-4 py-10 sm:px-6 lg:min-h-[calc(100dvh-var(--safe-top)-var(--safe-bottom))] lg:py-16">
      <section className="section-card w-full max-w-sm space-y-6">
        <h2 className="text-xl font-semibold tracking-tight">Sign in</h2>
        <Tabs
          value={role}
          onValueChange={(value) => {
            // The rest of the address leads back to the requested page.
            if (value === 'administrator') search.set('role', value)
            else search.delete('role')
            navigate({ search: search.toString(), hash: location.hash }, { replace: true })
          }}
        >
          <TabsList aria-label="Account type">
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
    </div>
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
      queryClient.removeQueries({
        predicate: (query) => query.queryKey[0] !== QUERY_KEYS.session[0],
      })
      queryClient.getMutationCache().clear()
      setCSRF(value.csrf_token)
      queryClient.setQueryData(QUERY_KEYS.session, value)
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
            placeholder="user@example.com"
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
          placeholder={trusted ? 'Enter your password' : 'Enter administrator password'}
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
      <Button className="w-full" loading={pending} type="submit">
        <SignInIcon aria-hidden="true" />
        Sign in
      </Button>
    </form>
  )
}
