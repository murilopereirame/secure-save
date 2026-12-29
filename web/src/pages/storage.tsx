import { ArrowLeft, ChevronDown, Cloud, Download, KeyRound, PlugZap, Search, X } from "lucide-react"
import { useEffect, useState, type FormEvent } from "react"
import { Field, IconButton, Loading, Panel, Problem, useAction } from "@/components/common"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Progress } from "@/components/ui/progress"
import { api, ApiError, download, problem, useApi, type Option, type Provider, type Question, type Remote, type Status } from "@/lib/api"
import { count, size } from "@/lib/format"

type Info = { remote: Remote | null; versions: number; size: number }

export function Storage({ status, stamp, onChange }: { status?: Status; stamp: string; onChange: () => Promise<void> }) {
  const { data, error, reload } = useApi<Info>("/api/storage")
  const [choosing, setChoosing] = useState(false)
  const [sheet, setSheet] = useState(false)
  const { busy, run } = useAction()
  useEffect(() => void reload(), [stamp, reload])
  if (!data) return <Loading error={error} />
  const moving = status?.phase === "moving"

  const connected = async () => {
    setChoosing(false)
    await Promise.all([reload(), onChange()])
  }

  return (
    <div className="max-w-3xl">
      <h1 className="mb-6">Cloud storage</h1>
      <div className="grid gap-4">
        {data.remote && (
          <Panel aria-label="In use" className="flex flex-wrap items-center gap-4 px-6 py-5">
            <Cloud className="size-5 flex-none" aria-hidden />
            <div className="min-w-0 flex-[1_1_200px]">
              <h2 className="text-base font-semibold">{data.remote.provider}</h2>
              <p className="break-words text-muted-foreground">
                {count(data.versions, "version")}, {size(data.size)}, in {data.remote.path}
              </p>
            </div>
            <div className="flex gap-2">
              <IconButton
                icon={PlugZap}
                label="Test connection"
                variant="outline"
                busy={busy === "test"}
                disabled={!!busy || (!!status && status.phase !== "idle")}
                onClick={() => run("test", () => api("POST", "/api/storage/test"), "Connected. Your backup can be read.")}
              />
              {!choosing && !moving && (
                <Button variant="outline" onClick={() => setChoosing(true)}>
                  Change provider
                </Button>
              )}
            </div>
          </Panel>
        )}
        {moving && (
          <Panel aria-label="Copying" className="p-6">
            <h2 className="text-base font-semibold">Copying to {status.target}</h2>
            <p className="mt-1 mb-4 text-muted-foreground">
              Every version is copied and checked before the switch. Nothing is deleted from {data.remote?.provider}.
            </p>
            <div className="flex items-center gap-3">
              <Progress value={status.percent} aria-label="Copy progress" />
              <span className="w-9 text-right tabular-nums">{status.percent}%</span>
            </div>
          </Panel>
        )}
        {(choosing || !data.remote) && !moving && <Connect current={data.remote} onClose={() => setChoosing(false)} onConnected={connected} />}
        {data.remote && (
          <Panel aria-label="Encryption password" className="flex flex-wrap items-center gap-4 px-6 py-5">
            <KeyRound className="size-5 flex-none" aria-hidden />
            <div className="flex-[1_1_200px]">
              <h2 className="text-base font-semibold">Encryption password</h2>
              <p className="text-muted-foreground">Keep a copy somewhere else. Without it, nobody can open your backups, including you.</p>
            </div>
            <IconButton icon={Download} label="Download recovery sheet" variant="outline" onClick={() => setSheet(true)} />
          </Panel>
        )}
      </div>
      {sheet && <Sheet onClose={() => setSheet(false)} />}
    </div>
  )
}

function Sheet({ onClose }: { onClose: () => void }) {
  const { busy, run } = useAction()
  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const password = new FormData(e.currentTarget).get("password")
    if (await run("sheet", () => download("POST", "/api/storage/recovery", "secure-save-recovery.txt", { password }))) onClose()
  }
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <form onSubmit={submit} className="grid gap-5">
          <DialogHeader>
            <DialogTitle>Download recovery sheet</DialogTitle>
            <DialogDescription>Confirm it's you with the password you sign in with.</DialogDescription>
          </DialogHeader>
          <Field id="confirm" name="password" type="password" label="Your password" autoComplete="current-password" required />
          <DialogFooter>
            <Button disabled={!!busy}>Download</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

const popular = ["drive", "onedrive", "dropbox", "b2", "s3", "webdav", "sftp", "pcloud", "mega", "protondrive"]

function Connect({ current, onClose, onConnected }: { current: Remote | null; onClose: () => void; onConnected: () => Promise<void> }) {
  const { data: providers, error } = useApi<Provider[]>("/api/providers")
  const [query, setQuery] = useState("")
  const [picked, setPicked] = useState<Provider>()
  if (!providers) return <Loading error={error} />

  if (picked) return <ProviderForm provider={picked} moving={!!current} onBack={() => setPicked(undefined)} onConnected={onConnected} />
  const q = query.trim().toLowerCase()
  const rank = (p: Provider) => (popular.indexOf(p.Prefix) + 1 || 99)
  const shown = providers
    .filter((p) => (q ? `${p.Description} ${p.Prefix}`.toLowerCase().includes(q) : rank(p) < 99))
    .sort((a, b) => rank(a) - rank(b) || a.Description.localeCompare(b.Description))

  return (
    <Panel aria-label="Choose a provider" className="p-6">
      <div className="flex min-h-9 items-center justify-between gap-4">
        <h2 className="text-base font-semibold">{current ? "Move backups to" : "Where should your saves be kept?"}</h2>
        {current && <IconButton icon={X} label="Close" onClick={onClose} />}
      </div>
      <div className="relative my-3">
        <Search className="pointer-events-none absolute top-2.5 left-3 size-4 text-muted-foreground" aria-hidden />
        <Input type="search" aria-label="Find a provider" placeholder={`Search ${providers.length} providers`} className="pl-9" value={query} onChange={(e) => setQuery(e.target.value)} />
      </div>
      <div className="grid grid-cols-[repeat(auto-fill,minmax(min(200px,100%),1fr))] gap-2">
        {shown.map((p) => (
          <Button key={p.Prefix} variant="outline" className="h-auto justify-start px-4 py-3 text-left whitespace-normal" onClick={() => setPicked(p)}>
            {title(p)}
          </Button>
        ))}
      </div>
      {shown.length === 0 && <p className="text-muted-foreground">No provider matches that search.</p>}
    </Panel>
  )
}

const titles: Record<string, string> = { s3: "Amazon S3 and compatible", sftp: "SFTP", b2: "Backblaze B2" }
const title = (p: Provider) => titles[p.Prefix] ?? p.Description.replace(/\.$/, "")

/** rclone limits some settings to a sub-provider: "A,B" means only those, "!A,B" all but those. */
export function applies(rule: string | undefined, provider: string) {
  if (!rule) return true
  const not = rule.startsWith("!")
  return rule.replace("!", "").split(",").includes(provider) !== not
}

const label = (name: string) => {
  const s = name.replace(/^config_/, "").replaceAll("_", " ")
  const fixed = s.replace(/\b(id|url|api|sse|kms|acl|tls|ssl|2fa|otp|mfa)\b/gi, (m) => m.toUpperCase()).replace(/^pass$/, "password")
  return fixed.charAt(0).toUpperCase() + fixed.slice(1)
}

function OptionField({ option: o, id, provider, value, onChange }: { option: Option; id: string; provider: string; value: string; onChange: (v: string) => void }) {
  const [first, ...rest] = o.Help.trim().split("\n")
  const hint = rest.join("\n").trim()
  const examples = (o.Examples ?? []).filter((e) => applies(e.Provider, provider))
  const choices = o.Type === "bool" ? [{ Value: "true", Help: "Yes" }, { Value: "false", Help: "No" }] : examples
  const select = o.Type === "bool" || (o.Exclusive && choices.length > 0)
  const needed = o.Required && !o.DefaultStr
  const same = first.replace(/\W/g, "").toLowerCase() === label(o.Name).replace(/\W/g, "").toLowerCase()
  const help = [same ? "" : first, hint].filter(Boolean).join("\n")
  const secret = o.IsPassword || (o.Sensitive && /secret|token|key|pass/.test(o.Name) && !/key_id|config_token/.test(o.Name))
  return (
    <Field id={id} label={label(o.Name)} hint={help} required={needed} autoComplete={secret ? "new-password" : "off"} spellCheck={false}
      type={secret ? "password" : "text"} placeholder={secret ? undefined : o.DefaultStr} value={value} onChange={(e) => onChange(e.target.value)}
      list={choices.length ? `${id}-list` : undefined}>
      {select ? (
        <select
          id={id}
          aria-describedby={help ? `${id}-hint` : undefined}
          required={needed}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          className="h-9 w-full rounded-md border border-input bg-card px-3 shadow-xs outline-none focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50"
        >
          <option value="">{needed ? "Choose" : "Default"}</option>
          {choices.filter((c) => c.Value).map((c) => (
            <option key={c.Value} value={c.Value}>
              {c.Help ? c.Help.split("\n")[0] : c.Value}
            </option>
          ))}
        </select>
      ) : choices.length ? (
        <>
          <Input id={id} list={`${id}-list`} aria-describedby={help ? `${id}-hint` : undefined} required={needed} autoComplete="off" placeholder={o.DefaultStr} value={value} onChange={(e) => onChange(e.target.value)} />
          <datalist id={`${id}-list`}>
            {choices.filter((c) => c.Value).map((c) => (
              <option key={c.Value} value={c.Value}>
                {c.Help.split("\n")[0]}
              </option>
            ))}
          </datalist>
        </>
      ) : undefined}
    </Field>
  )
}

function ProviderForm({ provider, moving, onBack, onConnected }: { provider: Provider; moving: boolean; onBack: () => void; onConnected: () => Promise<void> }) {
  const [values, setValues] = useState<Record<string, string>>({})
  const [path, setPath] = useState("secure-save")
  const [advanced, setAdvanced] = useState(false)
  const [remote, setRemote] = useState("")
  const [question, setQuestion] = useState<Question>()
  const [answer, setAnswer] = useState("")
  const [needsPassword, setNeedsPassword] = useState(false)
  const [password, setPassword] = useState("")
  const [error, setError] = useState("")
  const [busy, setBusy] = useState(false)

  const sub = values.provider ?? ""
  const options = (provider.Options ?? []).filter((o) => applies(o.Provider, sub))
  const set = (name: string) => (v: string) => setValues((all) => ({ ...all, [name]: v }))

  const forget = async (name: string) => {
    if (name) await api("DELETE", `/api/remotes/${name}`).catch(() => {})
  }
  const back = () => {
    void forget(remote)
    onBack()
  }

  const connect = async (name: string) => {
    try {
      await api("POST", "/api/storage", { name, type: provider.Prefix, provider: title(provider), path, password })
    } catch (e) {
      if (e instanceof ApiError && e.code === "needs_password" && !password) {
        setNeedsPassword(true)
        return
      }
      if (!needsPassword) {
        // Wrong settings: start over with what was typed.
        void forget(name)
        setRemote("")
        setQuestion(undefined)
      }
      throw e
    }
    await onConnected()
  }

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError("")
    try {
      if (needsPassword) return await connect(remote)
      let next: { name: string; question: Question | null }
      if (question) {
        next = await api("POST", `/api/remotes/${remote}/answer`, { state: question.state, result: answer || question.option.DefaultStr })
      } else {
        const parameters = Object.fromEntries(options.filter((o) => values[o.Name]).map((o) => [o.Name, values[o.Name]]))
        next = await api("POST", "/api/remotes", { type: provider.Prefix, parameters })
      }
      setRemote(next.name)
      setAnswer("")
      setQuestion(next.question ?? undefined)
      if (next.question?.error) setError(problem(new Error(next.question.error)))
      if (!next.question) await connect(next.name)
    } catch (e) {
      setError(problem(e))
    } finally {
      setBusy(false)
    }
  }

  const field = (o: Option) => <OptionField key={o.Name} id={`opt-${o.Name}`} option={o} provider={sub} value={values[o.Name] ?? ""} onChange={set(o.Name)} />

  return (
    <Panel aria-label={title(provider)} className="p-6">
      <div className="mb-5 flex items-center gap-2">
        <IconButton icon={ArrowLeft} label="Choose another provider" onClick={back} />
        <h2 className="text-base font-semibold">{title(provider)}</h2>
      </div>
      <form onSubmit={submit} className="grid gap-5">
        {needsPassword ? (
          <Field
            id="encryption"
            type="password"
            label="Encryption password"
            hint="There is already a backup in that folder. Its encryption password is on its recovery sheet."
            autoComplete="off"
            required
            autoFocus
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        ) : question ? (
          <OptionField key={question.state} id="answer" option={question.option} provider={sub} value={answer} onChange={setAnswer} />
        ) : (
          <>
            {options.filter((o) => !o.Advanced).map(field)}
            <Field id="path" label="Folder" hint="For S3 and other bucket storage, start with the bucket: my-bucket/secure-save" required value={path} onChange={(e) => setPath(e.target.value)} />
            {options.some((o) => o.Advanced) && (
              <Button type="button" variant="ghost" className="justify-self-start" aria-expanded={advanced} onClick={() => setAdvanced(!advanced)}>
                <ChevronDown className={advanced ? "rotate-180" : ""} />
                Advanced
              </Button>
            )}
            {advanced && options.filter((o) => o.Advanced).map(field)}
          </>
        )}
        <Problem>{error}</Problem>
        <Button className="justify-self-start" disabled={busy}>
          {busy ? "Connecting" : question && !needsPassword ? "Continue" : moving ? "Connect and copy" : "Connect"}
        </Button>
      </form>
    </Panel>
  )
}
