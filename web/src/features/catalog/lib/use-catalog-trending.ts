import { catalogQueryKey } from '@/lib/query-keys'
import { useEffect, useRef } from 'react'
import { useQueries } from '@tanstack/react-query'
import { params, queryClient } from '@/lib/api'
import { catalogAPI, usePublicSearch } from '@/features/catalog/lib/public-search'
import {
  trendingCategories,
  type CatalogTrending,
  type CatalogTrendingItem,
  type TrendingCategoryID,
  type TrendingPeriod,
} from './catalog-trending'
import type { CatalogCardFrame } from '../../../lib/catalog-cards'

export type CatalogTrendingSection = {
  id: TrendingCategoryID
  label: string
  frame: CatalogCardFrame
  items: CatalogTrendingItem[]
  isPending: boolean
  isFetching: boolean
  isPlaceholderData: boolean
}

export function useCatalogTrending({
  period,
  language,
  limit,
}: {
  period: TrendingPeriod
  language: string
  limit: number
}) {
  const visitor = usePublicSearch()
  // useQueries starts a new observer per key: the posters of the period shown
  // before stay on screen from the cache until the new ones arrive.
  const shownPeriod = useRef(period)
  const queryKey = (category: TrendingCategoryID, period: TrendingPeriod) =>
    catalogQueryKey(visitor, 'trending', category, period, language, limit)
  const queries = useQueries({
    queries: trendingCategories.map((category) => ({
      queryKey: queryKey(category.id, period),
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        catalogAPI<CatalogTrending>(
          `/catalog/trending?${params({ period, language, limit, category: category.id })}`,
          visitor,
          { signal },
        ),
      staleTime: 60_000,
      refetchInterval: false as const,
      placeholderData: () =>
        queryClient.getQueryData<CatalogTrending>(queryKey(category.id, shownPeriod.current)),
    })),
  })
  const shown = queries.some((query) => query.data && !query.isPlaceholderData)
  useEffect(() => {
    if (shown) shownPeriod.current = period
  }, [shown, period])

  const sections: CatalogTrendingSection[] = trendingCategories.map((category, index) => {
    const query = queries[index]
    const matched = query.data?.categories?.find((entry) => entry.id === category.id)
    return {
      ...category,
      items: matched?.items ?? [],
      isPending: query.isPending,
      isFetching: query.isFetching,
      isPlaceholderData: query.isPlaceholderData,
    }
  })

  const firstError = queries.find((query) => query.error)?.error

  return {
    sections,
    isPending: queries.some((query) => query.isPending),
    isFetching: queries.some((query) => query.isFetching),
    isPlaceholderData: queries.some((query) => query.isPlaceholderData),
    hasError: Boolean(firstError),
    firstError,
    retryFailed() {
      void Promise.allSettled(
        queries.filter((query) => query.isError).map((query) => query.refetch()),
      )
    },
  }
}
