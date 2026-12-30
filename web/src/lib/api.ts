import { useCallback, useEffect, useRef, useState } from "react"

export class ApiError extends Error {
  status: number
  code: string
  constructor(message: string, status: number, code: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

const sentence = (s: string) => s.charAt(0).toUpperCase() + s.slice(1) + (/[.?!]$/.test(s) ? "" : ".")

/** What went wrong, in words for the page. */
export const problem = (e: unknown) => sentence(e instanceof Error ? e.message : String(e))

async function request(method: string, path: string, body?: unknown) {
  let res: Response
  try {
    res = await fetch(path, {
      method,
      headers: body === undefined ? undefined : { "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch {
    throw new ApiError("the server can't be reached", 0, "")
  }
  if (!res.ok) {
    const { error = res.statusText, code = "" } = await res.json().catch(() => ({}))
    if (res.status === 401) window.dispatchEvent(new Event("signed-out"))
    throw new ApiError(error, res.status, code)
  }
  return res
}

export async function api<T = unknown>(method: string, path: string, body?: unknown): Promise<T> {
  return (await request(method, path, body)).json()
}

/** Saves an answer as a file. */
export async function download(method: string, path: string, name: string, body?: unknown) {
  const url = URL.createObjectURL(await (await request(method, path, body)).blob())
  const a = document.createElement("a")
  a.href = url
  a.download = name
  a.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

/** Loads a path, and again every `every` ms or when `reload` is called. */
export function useApi<T>(path: string, every = 0) {
  const [state, setState] = useState<{ path: string; data?: T; error?: string }>({ path })
  const latest = useRef(0)
  const reload = useCallback(async () => {
    const mine = ++latest.current
    try {
      const data = await api<T>("GET", path)
      if (mine === latest.current) setState({ path, data })
    } catch (e) {
      if (mine === latest.current) setState((s) => ({ path, data: s.path === path ? s.data : undefined, error: problem(e) }))
    }
  }, [path])
  useEffect(() => {
    void reload()
    const timer = every ? setInterval(() => document.hidden || void reload(), every) : undefined
    return () => {
      latest.current++
      clearInterval(timer)
    }
  }, [reload, every])
  const current = state.path === path ? state : { data: undefined, error: undefined }
  return { data: current.data, error: current.error, reload }
}

export type Session = { state: "setup" | "signed_out" | "signed_in" }
export type Remote = { name: string; type: string; provider: string; path: string }
export type Save = { platform: string; game: string; profile: string; file: string; saved: string; source: string }
export type Status = {
  phase: "idle" | "collecting" | "uploading" | "moving" | "restoring"
  percent: number
  queue: (Save & { platform_name: string; state: "waiting" | "uploading" | "done" })[] | null
  target?: string
  error?: string
  last_run?: string
  storage: Remote | null
}
export type Game = {
  platform: string
  platform_name: string
  id: string
  name: string
  versions: number
  saved: string
  status: "stored" | "waiting" | "uploading"
  cover: boolean
}
export type Version = Save & { id: string; size: number; added: number; profile_name?: string; restorable: boolean }
export type Run = { started: string; seconds: number; saves: number; uploaded: number; error?: string }
export type Device = { id: string; name: string; platform: string; platform_name: string; created: string; last_seen?: string }
export type Platform = { id: string; name: string }
export type Option = {
  Name: string
  Help: string
  Provider?: string
  DefaultStr: string
  Examples?: { Value: string; Help: string; Provider?: string }[]
  Required: boolean
  IsPassword: boolean
  Sensitive: boolean
  Exclusive: boolean
  Advanced: boolean
  Type: string
}
export type Provider = { Name: string; Prefix: string; Description: string; Options: Option[] | null }
export type Question = { state: string; option: Option; error?: string }
export type Source = {
  id: string
  name: string
  help: string
  ready: boolean
  summary: string
  error?: string
  configurable: boolean
  find: boolean
  fields: { key: string; label: string; value: string; placeholder?: string; number?: boolean; min?: number; max?: number; find?: boolean; profiles?: boolean }[] | null
}
export type Profile = { id: string; name: string; saves: number }
export type Found = { value: string; name: string }
export type Lookup = { enabled: boolean; platforms: string[] }
