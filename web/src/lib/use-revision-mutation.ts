import { useMutation } from '@tanstack/react-query'
import { api, commitRevisionQueryData, queryClient } from '@/lib/api'

export function useRevisionSave<TData, TPayload = TData>({
  queryKey,
  path,
  revisionOf,
  nextData,
  extraInvalidateKeys,
  onCommitted,
}: {
  queryKey: readonly unknown[]
  path: string
  revisionOf: (value: TData) => number
  nextData?: (result: TData, submitted: TPayload) => TData
  extraInvalidateKeys?: readonly (readonly unknown[])[]
  onCommitted: () => void
}) {
  return useMutation({
    mutationFn: (payload: TPayload) =>
      api<TData>(path, { method: 'PUT', body: JSON.stringify(payload) }),
    onMutate: () => queryClient.cancelQueries({ queryKey }),
    onSuccess: async (result, submitted) => {
      const committed = nextData ? nextData(result, submitted) : result
      await commitRevisionQueryData(queryKey, committed, revisionOf)
      onCommitted()
      await queryClient.invalidateQueries({ queryKey })
      if (extraInvalidateKeys) {
        await Promise.all(
          extraInvalidateKeys.map((key) => queryClient.invalidateQueries({ queryKey: key })),
        )
      }
    },
    onError: () => {
      void queryClient.invalidateQueries({ queryKey })
    },
  })
}
