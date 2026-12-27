/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useCallback, useEffect, useRef, useState } from 'react'

export type DetailedTestRunControl = ReturnType<typeof useDetailedTestRun>

/**
 * 详细测试的运行控制：同一时刻只允许一次运行。
 * 重新运行、取消与卸载都会中止在飞的请求；每次运行持有独立的 runId，
 * 被取代的旧运行返回的结果通过 isCurrent / finish 丢弃，不会覆盖新运行的状态。
 */
export function useDetailedTestRun(
  onRunningChange?: (running: boolean) => void
) {
  const [isRunning, setIsRunning] = useState(false)
  const abortRef = useRef<AbortController | null>(null)
  const runIdRef = useRef(0)
  const isRunningRef = useRef(false)
  // 通过 ref 调用父级回调，使 updateRunning 与卸载清理 effect 的引用保持稳定：
  // 父组件传入内联函数时，不会因重新渲染而重新执行清理逻辑
  const onRunningChangeRef = useRef(onRunningChange)
  useEffect(() => {
    onRunningChangeRef.current = onRunningChange
  }, [onRunningChange])

  const updateRunning = useCallback((running: boolean) => {
    isRunningRef.current = running
    setIsRunning(running)
    onRunningChangeRef.current?.(running)
  }, [])

  useEffect(
    () => () => {
      runIdRef.current += 1
      abortRef.current?.abort()
      abortRef.current = null
      // 测试进行中被卸载（如切换标签页）：请求已中止，需让父组件退出“运行中”状态
      if (isRunningRef.current) {
        isRunningRef.current = false
        onRunningChangeRef.current?.(false)
      }
    },
    []
  )

  // 开始一次新的运行：中止上一次运行，返回本次运行的 runId 与用于请求的 AbortController
  const start = useCallback(() => {
    const runId = ++runIdRef.current
    abortRef.current?.abort()
    const controller = new AbortController()
    abortRef.current = controller
    updateRunning(true)
    return { runId, controller }
  }, [updateRunning])

  // 取消当前运行：在飞请求被中止，其后续回调因 runId 失效而被忽略
  const cancel = useCallback(() => {
    runIdRef.current += 1
    abortRef.current?.abort()
    abortRef.current = null
    updateRunning(false)
  }, [updateRunning])

  // 当前运行是否仍是本次运行（未被取消、未被新的运行取代）
  const isCurrent = useCallback(
    (runId: number) => runIdRef.current === runId,
    []
  )

  // 本次运行结束时调用；只有当前运行会退出“运行中”状态
  const finish = useCallback(
    (runId: number) => {
      if (runIdRef.current !== runId) return false
      abortRef.current = null
      updateRunning(false)
      return true
    },
    [updateRunning]
  )

  return { isRunning, start, cancel, isCurrent, finish }
}
