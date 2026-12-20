import type { ComponentProps } from 'react'
import { PageHeader } from '@/components/common'
import { useDetailBackLink, type BackLink } from './detail-navigation'

export function DetailPageHeader({
  back,
  ...props
}: Omit<ComponentProps<typeof PageHeader>, 'back'> & { back: BackLink }) {
  const target = useDetailBackLink(back)
  return <PageHeader {...props} back={target} />
}
