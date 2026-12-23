import { createContext, useContext } from 'react'
import type { PublicInfo } from '@/features/connections/lib/public-types'
import { api, apiStreamNDJSON } from '@/lib/api'
import { forgetRejectedCredential } from '@/features/connections/lib/public-credentials'
import { routes } from '@/app/navigation/routes'

export type PublicSearchAccess = {
  trusted?: boolean
  configuration: string
  credential: string
  scope: string
  info: PublicInfo
}
export const PublicSearchContext = createContext<PublicSearchAccess | null>(null)
export const usePublicSearch = () => useContext(PublicSearchContext)

export function catalogSearchPath(visitor: PublicSearchAccess | null): string {
  return visitor?.trusted
    ? routes.trusted.search
    : visitor
      ? routes.public.search
      : routes.browse.search
}

export function catalogTorrentsPath(visitor: PublicSearchAccess | null): string {
  return visitor?.trusted
    ? routes.trusted.searchTorrents
    : visitor
      ? routes.public.searchTorrents
      : routes.browse.searchTorrents
}

export function catalogTrendingPath(visitor: PublicSearchAccess | null): string {
  return visitor?.trusted
    ? routes.trusted.trending
    : visitor
      ? routes.public.trending
      : routes.browse.trending
}

export async function visitorAPI<T>(
  path: string,
  visitor: PublicSearchAccess,
  init: RequestInit = {},
) {
  const headers = new Headers(init.headers)
  if (visitor.configuration) headers.set('Authorization', `Bearer ${visitor.configuration}`)
  try {
    return await api<T>(`/${visitor.trusted ? 'trusted' : 'public'}${path}`, {
      ...init,
      headers,
      cache: 'no-store',
    })
  } catch (error) {
    forgetRejectedCredential(error, visitor.credential, visitor.info)
    throw error
  }
}

export function catalogAPI<T>(
  path: string,
  visitor: PublicSearchAccess | null,
  init: RequestInit = {},
) {
  return visitor ? visitorAPI<T>(path, visitor, init) : api<T>(path, init)
}

export async function catalogStreamNDJSON<T>(
  path: string,
  visitor: PublicSearchAccess | null,
  init: RequestInit,
  onMessage: (value: T) => void,
) {
  if (!visitor) {
    return apiStreamNDJSON<T>(path, init, onMessage)
  }
  const headers = new Headers(init.headers)
  if (visitor.configuration) headers.set('Authorization', `Bearer ${visitor.configuration}`)
  try {
    return await apiStreamNDJSON<T>(
      `/${visitor.trusted ? 'trusted' : 'public'}${path}`,
      {
        ...init,
        headers,
        cache: 'no-store',
      },
      onMessage,
    )
  } catch (error) {
    forgetRejectedCredential(error, visitor.credential, visitor.info)
    throw error
  }
}
