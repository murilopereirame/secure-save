import { Globe, Pencil, Plus, Puzzle, Radar, RotateCw } from "lucide-react"
import { useEffect, useState, type FormEvent } from "react"
import { Field, IconButton, Loading, Panel, Problem, useAction } from "@/components/common"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Switch } from "@/components/ui/switch"
import { api, problem, useApi, type Found, type Lookup, type Profile, type Source } from "@/lib/api"
import { count } from "@/lib/format"

export function Plugins() {
  const { data: sources, error, reload } = useApi<Source[]>("/api/sources", 15000)
  if (!sources) return <Loading error={error} />

  return (
    <div className="max-w-3xl">
      <h1 className="mb-2">Plugins</h1>
      <p className="mb-6 text-muted-foreground">Plugins fetch saves from other services, for consoles that can't send their own.</p>
      <div className="grid gap-4">
        {sources.map((s) => (
          <SourceCard key={s.id} source={s} onSaved={reload} />
        ))}
        <LookupCard />
      </div>
    </div>
  )
}

const list = new Intl.ListFormat("en")

function LookupCard() {
  const { data: lookup, error, reload } = useApi<Lookup>("/api/lookup")
  const { busy, run } = useAction()
  const change = (enabled: boolean) => run("save", () => api("PUT", "/api/lookup", { enabled }).then(reload))
  return (
    <Panel aria-labelledby="lookup" className="flex items-center gap-4 px-6 py-5">
      <Globe className="size-5 flex-none" aria-hidden />
      <div className="min-w-0 flex-1">
        <h2 id="lookup" className="text-base font-semibold">
          Online titles and covers
        </h2>
        <p id="lookup-about" className="text-muted-foreground">
          Finds titles and covers that your consoles didn't send. GitHub, PlayStation, Nintendo and Steam can see which covers are fetched.
        </p>
        {lookup && <p className="mt-2 text-[13px] text-muted-foreground">Works for {list.format(lookup.platforms)}.</p>}
        <Problem>{error}</Problem>
      </div>
      {lookup && <Switch checked={lookup.enabled} disabled={!!busy} onCheckedChange={change} aria-labelledby="lookup" aria-describedby="lookup-about" />}
    </Panel>
  )
}

function SourceCard({ source, onSaved }: { source: Source; onSaved: () => void }) {
  const [editing, setEditing] = useState(false)
  return (
    <Panel aria-label={source.name} className="flex items-center gap-4 px-6 py-5">
      <Puzzle className="size-5 flex-none" aria-hidden />
      <div className="min-w-0 flex-1">
        <h2 className="text-base font-semibold">{source.name}</h2>
        <p className="break-words text-muted-foreground">{source.ready ? source.summary : "Not connected yet"}</p>
        <Problem>{source.error && problem(new Error(source.error))}</Problem>
      </div>
      {source.configurable && (
        <IconButton
          icon={source.ready ? Pencil : Plus}
          label={source.ready ? `Change ${source.name}` : `Connect ${source.name}`}
          tip={source.ready ? "Change" : "Connect"}
          variant="outline"
          onClick={() => setEditing(true)}
        />
      )}
      {editing && <SourceForm source={source} onClose={() => setEditing(false)} onSaved={onSaved} />}
    </Panel>
  )
}

function SourceForm({ source, onClose, onSaved }: { source: Source; onClose: () => void; onSaved: () => void }) {
  const [fields] = useState(source.fields ?? [])
  const [values, setValues] = useState(() => Object.fromEntries(fields.map((f) => [f.key, f.value])))
  const [found, setFound] = useState<Found[]>()
  const { busy, run } = useAction()
  const set = (key: string, value: string) => setValues((v) => ({ ...v, [key]: value }))

  const find = (key: string) =>
    run("find", async () => {
      const all = await api<Found[]>("POST", `/api/sources/${source.id}/find`, values)
      setFound(all)
      if (all.length === 1) set(key, all[0].value)
    })
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (await run("save", () => api("PUT", `/api/sources/${source.id}`, values), `${source.name} is connected. Its saves will be backed up.`)) {
      onSaved()
      onClose()
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <form onSubmit={submit} className="grid gap-5">
          <DialogHeader>
            <DialogTitle>Connect {source.name}</DialogTitle>
            <DialogDescription>{source.help}</DialogDescription>
          </DialogHeader>
          {fields.map((f) => {
            if (f.profiles) return <Profiles key={f.key} source={source} label={f.label} values={values} value={values[f.key]} onChange={(v) => set(f.key, v)} />
            const id = `source-${f.key}`
            const input = (
              <Input
                id={id}
                required
                autoComplete="off"
                type={f.number ? "number" : "text"}
                min={f.min}
                max={f.max}
                placeholder={f.placeholder}
                value={values[f.key]}
                onChange={(e) => set(f.key, e.target.value)}
              />
            )
            return (
              <div key={f.key} className="grid gap-3">
                <Field id={id} label={f.label}>
                  {f.find && source.find ? (
                    <div className="flex gap-2">
                      {input}
                      <IconButton icon={Radar} label="Find it on the network" variant="outline" busy={busy === "find"} onClick={() => find(f.key)} />
                    </div>
                  ) : (
                    input
                  )}
                </Field>
                {f.find && found?.length === 0 && <p className="text-muted-foreground">Nothing answered. The console's network settings show its address.</p>}
                {f.find && !!found?.length && (
                  <div className="flex flex-wrap gap-2">
                    {found.map((c) => (
                      <Button key={c.value} type="button" variant={c.value === values[f.key] ? "secondary" : "outline"} aria-pressed={c.value === values[f.key]} onClick={() => set(f.key, c.value)}>
                        {c.name ? `${c.name} (${c.value})` : c.value}
                      </Button>
                    ))}
                  </div>
                )}
              </div>
            )
          })}
          <DialogFooter>
            <Button disabled={!!busy}>{busy === "save" ? "Connecting" : "Connect"}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

// Nothing chosen. The server refuses it, and "" means everyone.
const nobody = "-"

function Profiles({ source, label, values, value, onChange }: { source: Source; label: string; values: Record<string, string>; value: string; onChange: (value: string) => void }) {
  const [some, setSome] = useState(value !== "")
  const [all, setAll] = useState<Profile[]>()
  const [error, setError] = useState("")
  const { busy, run } = useAction()
  const chosen = value.split(",")

  const load = () =>
    run("load", async () => {
      setError("")
      try {
        const list = await api<Profile[]>("POST", `/api/sources/${source.id}/profiles`, values)
        setAll(list)
        const kept = value && value !== nobody ? list.filter((p) => chosen.includes(p.id)) : list
        onChange(kept.map((p) => p.id).join(",") || nobody)
      } catch (e) {
        setError(problem(e))
      }
    })
  // Those chosen before are looked up once, when the form opens.
  useEffect(() => {
    if (some) void load()
  }, [])
  const toggle = (everyone: boolean) => {
    setSome(!everyone)
    onChange(everyone ? "" : nobody)
    if (!everyone) void load()
  }
  const pick = (id: string, on: boolean) =>
    onChange(all!.filter((p) => (p.id === id ? on : chosen.includes(p.id))).map((p) => p.id).join(",") || nobody)

  return (
    <fieldset className="grid gap-3">
      <legend className="mb-2 text-sm leading-none font-medium">{label}</legend>
      <div className="flex items-center gap-3">
        <Switch id="everyone" checked={!some} onCheckedChange={toggle} />
        <Label htmlFor="everyone" className="font-normal">
          Back up all of them, also new ones
        </Label>
      </div>
      {some && (
        <div className="grid gap-3 rounded-md border p-3">
          {!all && !error && <p className="text-muted-foreground">Asking the console</p>}
          {all?.map((p) => (
            <div key={p.id} className="flex items-center gap-3">
              <Checkbox id={`profile-${p.id}`} checked={chosen.includes(p.id)} onCheckedChange={(on) => pick(p.id, on === true)} />
              <Label htmlFor={`profile-${p.id}`} className="min-w-0 flex-1 justify-between font-normal">
                <span className="min-w-0 break-words">{p.name || p.id}</span>
                <span className="flex-none text-muted-foreground">{count(p.saves, "save")}</span>
              </Label>
            </div>
          ))}
          {error && (
            <div className="flex items-center justify-between gap-3">
              <Problem>{error}</Problem>
              <IconButton icon={RotateCw} label="Try again" variant="outline" busy={busy === "load"} onClick={load} />
            </div>
          )}
        </div>
      )}
    </fieldset>
  )
}
