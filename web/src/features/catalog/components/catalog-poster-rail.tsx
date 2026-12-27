import { InfoTip } from '@/components/ui/info-tip'
import {
  memo,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type CSSProperties,
} from 'react'
import {
  AppWindowIcon,
  BellIcon,
  BookOpenIcon,
  CaretLeftIcon,
  CaretRightIcon,
  FilmStripIcon,
  GameControllerIcon,
  MagnifyingGlassIcon,
  MusicNotesIcon,
  PlusIcon,
  WarningCircleIcon,
} from '@phosphor-icons/react'
import type { Icon } from '@phosphor-icons/react'
import { Link } from 'react-router'

import {
  resolveCatalogCardRatio,
  type CatalogCardFrame,
  type CatalogCategoryID,
} from '@/lib/catalog-cards'
import { cn } from '@/lib/utils'
import { isAllowedCoverURL } from '@/features/catalog/components/catalog-cover'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import { Skeleton } from '@/components/ui/skeleton'

export type CatalogPosterCardItem = {
  id: number
  key?: string
  title: string
  subtitle?: string
  cover?: string
  summary: string
  metric: string
  metricTitle?: string
  to: string
  onSelect?: () => void
  unavailable?: boolean
  alertActive?: boolean
  alertStatus?: 'watching' | 'retrying'
}

const categoryIcons: Record<CatalogCategoryID | 'catalog', Icon> = {
  videos: FilmStripIcon,
  games: GameControllerIcon,
  software: AppWindowIcon,
  music: MusicNotesIcon,
  books: BookOpenIcon,
  catalog: MagnifyingGlassIcon,
}

export const CatalogPosterCard = memo(function CatalogPosterCard({
  item,
  frame,
  icon: FallbackIcon,
  state,
  eager = false,
  onFrameResize,
}: {
  item: CatalogPosterCardItem
  frame: CatalogCardFrame
  icon: Icon
  state: unknown
  eager?: boolean
  onFrameResize?: () => void
}) {
  const titleId = useId()
  const metaId = useId()
  const imgRef = useRef<HTMLImageElement>(null)
  const [failedSrc, setFailedSrc] = useState('')
  const [loadedImage, setLoadedImage] = useState<{
    src: string
    width: number
    height: number
  } | null>(null)
  const activeCover =
    isAllowedCoverURL(item.cover) && failedSrc !== item.cover ? item.cover : undefined

  const recordDimensions = useCallback((src: string, img: HTMLImageElement | null) => {
    if (!img || img.naturalWidth <= 0 || img.naturalHeight <= 0) return
    const width = img.naturalWidth
    const height = img.naturalHeight
    setLoadedImage((current) =>
      current && current.src === src && current.width === width && current.height === height
        ? current
        : { src, width, height },
    )
  }, [])

  useLayoutEffect(() => {
    if (!activeCover || frame === 'icon') return
    const img = imgRef.current
    if (img?.complete && img.naturalWidth > 0 && img.naturalHeight > 0) {
      recordDimensions(activeCover, img)
    }
  }, [activeCover, frame, recordDimensions])

  const matchedImage = activeCover && loadedImage?.src === activeCover ? loadedImage : null
  const cardRatio = resolveCatalogCardRatio(frame, matchedImage?.width, matchedImage?.height)
  const prevRatioRef = useRef(cardRatio)

  useLayoutEffect(() => {
    if (prevRatioRef.current === cardRatio) return
    prevRatioRef.current = cardRatio
    onFrameResize?.()
  }, [cardRatio, onFrameResize])

  const cardStyle = { '--card-ratio': String(cardRatio) } as CSSProperties
  const cardClassName = cn(
    // Reduced motion gives every element a very short transition. The rail would
    // then measure the old width of a card that just changed.
    'transition-none',
    'group relative block w-[calc(var(--card-h)*var(--card-ratio))] shrink-0 rounded-2xl outline-none hover:z-10 focus-visible:z-10',
    frame === 'portrait'
      ? '[--card-h:13.5rem] sm:[--card-h:15rem]'
      : '[--card-h:9rem] sm:[--card-h:10rem]',
    item.onSelect && 'cursor-pointer text-left',
  )

  const cardBody = (
    <>
      <div
        data-slot="catalog-card-frame"
        data-frame={frame}
        data-unavailable={item.unavailable || undefined}
        className="relative h-(--card-h) w-full overflow-hidden rounded-2xl bg-card shadow-xs transition-[transform,box-shadow] duration-300 ease-[cubic-bezier(0.22,1,0.36,1)] hover:will-change-transform group-hover:scale-[1.05] group-hover:shadow-[0_14px_30px_-10px_rgb(0_0_0/0.75)] group-focus-visible:scale-[1.05] group-focus-visible:shadow-[0_14px_30px_-10px_rgb(0_0_0/0.75)] group-focus-visible:outline-2 group-focus-visible:-outline-offset-2 group-focus-visible:outline-primary motion-reduce:transition-none motion-reduce:group-hover:scale-none motion-reduce:group-focus-visible:scale-none"
      >
        {activeCover ? (
          <img
            ref={imgRef}
            src={activeCover}
            alt=""
            loading={eager ? 'eager' : 'lazy'}
            decoding="async"
            referrerPolicy="no-referrer"
            className={cn(
              'block h-full w-full object-contain',
              frame === 'icon' ? 'bg-muted/40 p-7' : 'bg-muted',
              item.unavailable &&
                'opacity-50 grayscale transition-opacity duration-300 group-hover:opacity-70 group-focus-visible:opacity-70 motion-reduce:transition-none',
            )}
            onLoad={
              frame === 'icon'
                ? undefined
                : (event) => recordDimensions(activeCover, event.currentTarget)
            }
            onError={() => setFailedSrc(activeCover)}
          />
        ) : (
          <div
            aria-hidden="true"
            className={cn(
              'flex h-full w-full items-center justify-center bg-muted/50 text-muted-foreground/70',
              item.unavailable &&
                'opacity-45 transition-opacity duration-300 group-hover:opacity-65 group-focus-visible:opacity-65 motion-reduce:transition-none',
            )}
          >
            <FallbackIcon size={36} aria-hidden="true" />
          </div>
        )}
        {(item.alertStatus === 'retrying' ||
          item.alertStatus === 'watching' ||
          item.alertActive) && (
          <span
            title={
              item.alertStatus === 'retrying' ? 'Alert delivery retrying' : 'Release alert active'
            }
            aria-label={
              item.alertStatus === 'retrying' ? 'Alert delivery retrying' : 'Release alert active'
            }
            className={cn(
              'absolute top-2 right-2 flex size-7 items-center justify-center rounded-full bg-background/85 shadow-xs backdrop-blur-sm',
              item.alertStatus === 'retrying' ? 'text-destructive' : 'text-primary',
            )}
          >
            {item.alertStatus === 'retrying' ? (
              <WarningCircleIcon size={15} weight="fill" aria-hidden="true" />
            ) : (
              <BellIcon size={15} weight="fill" aria-hidden="true" />
            )}
          </span>
        )}
      </div>
      <div className="mt-2.5 space-y-0.5 px-0.5">
        <p
          id={titleId}
          data-slot="catalog-card-title"
          className="line-clamp-2 text-sm leading-snug font-medium text-foreground transition-colors group-hover:text-primary"
        >
          {item.title}
        </p>
        <div id={metaId} className="space-y-0.5 text-xs text-muted-foreground">
          {item.subtitle && (
            <p
              data-slot="catalog-card-subtitle"
              title={item.subtitle}
              className="truncate text-foreground/80"
            >
              {item.subtitle}
            </p>
          )}
          <p className="truncate">{item.summary}</p>
          <p title={item.metricTitle} className="truncate text-muted-foreground/80">
            {item.metric}
          </p>
        </div>
      </div>
    </>
  )
  if (item.onSelect) {
    return (
      <button
        type="button"
        onClick={item.onSelect}
        aria-labelledby={titleId}
        aria-describedby={metaId}
        data-slot="catalog-card"
        style={cardStyle}
        className={cardClassName}
      >
        {cardBody}
      </button>
    )
  }
  return (
    <Link
      to={item.to}
      state={state}
      aria-labelledby={titleId}
      aria-describedby={metaId}
      data-slot="catalog-card"
      style={cardStyle}
      className={cardClassName}
    >
      {cardBody}
    </Link>
  )
})

// Coming back from a title finds each rail where it was left. Another search or
// period starts from the first card. Cards take their real width as their poster
// loads, so a place is the first visible card and how far it is scrolled past.
type RailPlace = { index: number; start: number; offset: number }
const railPlaces = { view: '', places: new Map<string, RailPlace>() }

function cardStart(node: Element, card: Element) {
  return card.getBoundingClientRect().left - node.children[0].getBoundingClientRect().left
}

function readRailPlace(node: Element): RailPlace {
  const index = Array.from(node.children).findIndex(
    (card) => cardStart(node, card) + card.clientWidth > node.scrollLeft,
  )
  const start = cardStart(node, node.children[index])
  return { index, start, offset: node.scrollLeft - start }
}

const railScrollDuration = 450

export const CatalogPosterRail = memo(function CatalogPosterRail({
  category,
  items,
  loading,
  loadingLabel,
  emptyMessage,
  countLabel,
  countHelp,
  eagerRow,
  listState,
  resetScrollKey,
  dimmed = false,
  hasMore = false,
  loadingMore = false,
  onLoadMore,
}: {
  category: { id: CatalogCategoryID | 'catalog'; label: string; frame: CatalogCardFrame }
  items: CatalogPosterCardItem[]
  loading: boolean
  loadingLabel: string
  emptyMessage?: string
  countLabel?: string
  countHelp?: string
  eagerRow: boolean
  listState: unknown
  resetScrollKey: string
  dimmed?: boolean
  hasMore?: boolean
  loadingMore?: boolean
  onLoadMore?: () => void
}) {
  const headingId = useId()
  const railRef = useRef<HTMLDivElement>(null)
  const arrowScroll = useRef<{ target: Element; frame: number } | null>(null)
  const [scrollState, setScrollState] = useState({ left: false, right: false })
  const Icon = categoryIcons[category.id]

  const measureScroll = useCallback(() => {
    const node = railRef.current
    if (!node) {
      setScrollState((current) =>
        current.left || current.right ? { left: false, right: false } : current,
      )
      return
    }
    const left = node.scrollLeft > 4
    const right = node.scrollLeft + node.clientWidth < node.scrollWidth - 4
    setScrollState((current) =>
      current.left === left && current.right === right ? current : { left, right },
    )
  }, [])

  // Keeps the visible cards still when the ones before them change width.
  const followResize = useCallback(() => {
    const node = railRef.current
    const place = railPlaces.places.get(category.id)
    const card = place && node?.children.item(place.index)
    if (node && card) {
      const shift = cardStart(node, card) - place.start
      if (Math.abs(shift) >= 1) {
        place.start += shift
        node.scrollLeft += shift
      }
    }
    measureScroll()
  }, [category.id, measureScroll])

  const stopArrowScroll = useCallback(() => {
    if (!arrowScroll.current) return
    cancelAnimationFrame(arrowScroll.current.frame)
    arrowScroll.current = null
  }, [])

  const shown = !loading && items.length > 0
  useEffect(() => {
    const node = railRef.current
    if (!node) return
    if (railPlaces.view !== resetScrollKey) {
      railPlaces.view = resetScrollKey
      railPlaces.places.clear()
    }
    const place = railPlaces.places.get(category.id)
    const card = place && node.children.item(place.index)
    if (card) place.start = cardStart(node, card)
    node.scrollLeft = card ? place.start + place.offset : 0
    measureScroll()
    const observer = new ResizeObserver(followResize)
    observer.observe(node)
    return () => {
      observer.disconnect()
      stopArrowScroll()
    }
  }, [resetScrollKey, category.id, shown, measureScroll, followResize, stopArrowScroll])

  useEffect(() => {
    followResize()
  }, [items, hasMore, followResize])

  // A distance fixed on click would stop between two cards when posters load on
  // the way. Follow the target card instead.
  function scrollByDirection(direction: -1 | 1) {
    const node = railRef.current
    if (!node) return
    const cards = Array.from(node.children)
    const position = (card: Element) =>
      Math.min(cardStart(node, card), node.scrollWidth - node.clientWidth)
    // Another click during the scroll continues from the card it was heading to.
    const origin = arrowScroll.current ? position(arrowScroll.current.target) : node.scrollLeft
    const ahead = cards.filter((card) => (position(card) - origin) * direction > 4)
    const last = ahead.at(-1)
    if (!last) return
    // Cards stay visible over the end padding. One more pixel absorbs rounding.
    const visible = node.clientWidth - parseFloat(getComputedStyle(node).paddingLeft) + 1
    const end = (card: Element) => cardStart(node, card) + card.clientWidth
    // Right starts with the first card that was not whole, left ends with the last one.
    const target =
      ahead.find((card) =>
        direction > 0 ? end(card) > origin + visible : end(last) <= position(card) + visible,
      ) ?? last

    const distance = position(target) - node.scrollLeft
    stopArrowScroll()
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
      node.scrollLeft = position(target)
      // Before the scroll event: a poster can load between the two.
      rememberPlace(node)
      return
    }
    let start: number | undefined
    const step = (now: number) => {
      start ??= now
      const remaining = Math.max(0, 1 - (now - start) / railScrollDuration)
      node.scrollLeft = position(target) - distance * remaining ** 3
      if (remaining > 0) arrowScroll.current = { target, frame: requestAnimationFrame(step) }
      else stopArrowScroll()
    }
    arrowScroll.current = { target, frame: requestAnimationFrame(step) }
  }

  function rememberPlace(node: Element) {
    railPlaces.places.set(category.id, readRailPlace(node))
  }

  const canScroll = scrollState.left || scrollState.right

  return (
    <section
      aria-labelledby={headingId}
      data-slot="catalog-rail"
      data-category={category.id}
      className="min-w-0 space-y-3"
    >
      <div className="flex items-center justify-between gap-3">
        <div className="flex min-w-0 items-center gap-2.5">
          <Icon size={20} aria-hidden="true" className="shrink-0 text-primary" />
          <h2 id={headingId} className="section-title">
            {category.label}
          </h2>
          {countLabel && !loading && (
            <span className="text-xs text-muted-foreground tabular-nums">{countLabel}</span>
          )}
          {countHelp && !loading && (
            <InfoTip label={`${category.label} count`} size="sm">
              {countHelp}
            </InfoTip>
          )}
        </div>
        {!loading && canScroll && (
          <div className="flex shrink-0 items-center gap-1.5">
            <Button
              type="button"
              variant="outline"
              size="icon"
              disabled={!scrollState.left}
              aria-label={`Scroll ${category.label} left`}
              onClick={() => scrollByDirection(-1)}
            >
              <CaretLeftIcon aria-hidden="true" />
            </Button>
            <Button
              type="button"
              variant="outline"
              size="icon"
              disabled={!scrollState.right}
              aria-label={`Scroll ${category.label} right`}
              onClick={() => scrollByDirection(1)}
            >
              <CaretRightIcon aria-hidden="true" />
            </Button>
          </div>
        )}
      </div>

      {loading ? (
        <div aria-busy="true" aria-label={loadingLabel} className="flex gap-4 overflow-hidden pb-2">
          {Array.from({ length: 6 }, (_, index) => (
            <div key={index} className="w-36 shrink-0 space-y-2 sm:w-40">
              <Skeleton
                className={cn(
                  'w-full rounded-2xl',
                  category.frame === 'portrait' ? 'aspect-[2/3]' : 'aspect-square',
                )}
              />
              <Skeleton className="h-4 w-4/5" />
              <Skeleton className="h-3 w-3/5" />
              <Skeleton className="h-3 w-2/5" />
            </div>
          ))}
        </div>
      ) : items.length > 0 ? (
        <div
          ref={railRef}
          onScroll={(event) => {
            // First, or a width that just changed would be taken for a scroll.
            followResize()
            rememberPlace(event.currentTarget)
          }}
          className={cn(
            '-mx-2 -mt-2 flex min-w-0 scroll-px-2 gap-4 overflow-x-auto overscroll-x-contain px-2 pt-2 pb-2 transition-opacity duration-150 [scrollbar-width:thin]',
            dimmed && 'opacity-70',
          )}
        >
          {items.map((item, index) => (
            <CatalogPosterCard
              key={item.key ?? item.id}
              item={item}
              frame={category.frame}
              icon={Icon}
              state={listState}
              eager={eagerRow && index < 6}
              onFrameResize={followResize}
            />
          ))}
          {hasMore && onLoadMore && (
            <div className="w-36 shrink-0 sm:w-40">
              <button
                type="button"
                // A disabled button would lose the keyboard focus while it loads.
                aria-disabled={loadingMore || undefined}
                aria-busy={loadingMore || undefined}
                aria-label={`Show more ${category.label}`}
                onClick={loadingMore ? undefined : onLoadMore}
                className={cn(
                  'glass-surface flex w-full flex-col items-center justify-center gap-2 rounded-2xl px-3 text-center text-sm font-medium text-muted-foreground transition-colors hover:bg-white/[0.08] hover:text-foreground aria-disabled:pointer-events-none aria-disabled:opacity-50',
                  category.frame === 'portrait' ? 'aspect-[2/3]' : 'aspect-square',
                )}
              >
                {loadingMore ? (
                  <Spinner className="size-6" />
                ) : (
                  <>
                    <PlusIcon size={24} aria-hidden="true" />
                    <span>Show more</span>
                  </>
                )}
              </button>
            </div>
          )}
        </div>
      ) : emptyMessage ? (
        <p className="glass-surface rounded-2xl px-4 py-4 text-sm text-muted-foreground">
          {emptyMessage}
        </p>
      ) : null}
    </section>
  )
})
