'use client'

import { useCallback, useLayoutEffect, useState } from 'react'
import { api } from './api'

export function useJson<T>(path: string | null, authenticated = false) {
  const [request, setRequest] = useState(0)
  const [result, setResult] = useState<{ path: string; data?: T; error?: unknown }>()
  const reload = useCallback(() => setRequest(value => value + 1), [])

  // Fetch in parallel with the entrance animation.
  useLayoutEffect(() => {
    if (!path) return
    const controller = new AbortController()
    api<T>(path, { authenticated, signal: controller.signal }).then(
      data => { if (!controller.signal.aborted) setResult({ path, data }) },
      error => {
        if (!controller.signal.aborted) {
          setResult(previous => ({ path, data: previous?.path === path ? previous.data : undefined, error }))
        }
      },
    )
    return () => controller.abort()
  }, [path, authenticated, request])

  const current = result?.path === path ? result : undefined
  return { data: current?.data, error: current?.error, loading: Boolean(path && !current), reload }
}
