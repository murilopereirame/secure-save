import { Copy, Gamepad2, Pencil, Plus, Radar, Trash2 } from "lucide-react"
import { useState, type FormEvent } from "react"
import { toast } from "sonner"
import { Field, IconButton, Loading, Panel, Problem, useAction } from "@/components/common"
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { api, problem, useApi, type Device, type Found, type Source } from "@/lib/api"
import { knownPlatforms, platformName, whenInText } from "@/lib/format"

export function Consoles() {
  const sources = useApi<Source[]>("/api/sources", 15000)
  const { data: devices, error, reload } = useApi<Device[]>("/api/devices", 15000)
  const [adding, setAdding] = useState(false)
  const [removing, setRemoving] = useState<Device>()
  const { busy, run } = useAction()
  if (!devices) return <Loading error={error} />

  return (
    <div className="max-w-3xl">
      <div className="mb-6 flex items-center justify-between">
        <h1>Consoles</h1>
        <IconButton icon={Plus} label="Add a console" variant="default" onClick={() => setAdding(true)} />
      </div>
      <div className="grid gap-4">
        {sources.data?.map((s) => <SourceCard key={s.id} source={s} onSaved={sources.reload} />)}
        <Problem>{sources.error}</Problem>
        {devices.map((d) => (
          <Panel key={d.id} aria-label={d.name} className="flex items-center gap-4 px-6 py-5">
            <Gamepad2 className="size-5 flex-none" aria-hidden />
            <div className="min-w-0 flex-1">
              <h2 className="text-base font-semibold break-words">{d.name}</h2>
              <p className="text-muted-foreground">
                {platformName(d.platform)}, {d.last_seen ? `last seen ${whenInText(d.last_seen)}` : "not seen yet"}
              </p>
            </div>
            <IconButton icon={Trash2} label={`Remove ${d.name}`} tip="Remove" onClick={() => setRemoving(d)} />
          </Panel>
        ))}
        {devices.length === 0 && (
          <p className="text-muted-foreground">
            {sources.data?.length ? "Add other consoles here. Each gets its own key for sending its saves." : "Add a console to get a key. Its homebrew uses the key to send its saves here."}
          </p>
        )}
      </div>
      {adding && <Add onClose={() => setAdding(false)} onAdded={reload} />}
      <AlertDialog open={!!removing} onOpenChange={(open) => !open && setRemoving(undefined)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Remove {removing?.name}?</AlertDialogTitle>
            <AlertDialogDescription>Its key stops working at once. The saves it sent stay in your backup.</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <Button
              variant="destructive"
              disabled={!!busy}
              onClick={async () => {
                if (await run("remove", () => api("DELETE", `/api/devices/${removing!.id}`))) setRemoving(undefined)
                void reload()
              }}
            >
              Remove
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

function Add({ onClose, onAdded }: { onClose: () => void; onAdded: () => void }) {
  const [key, setKey] = useState("")
  const { busy, run } = useAction()

  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const f = Object.fromEntries(new FormData(e.currentTarget)) as Record<string, string>
    const typed = f.platform.trim().toLowerCase()
    const platform = knownPlatforms.find(([, name]) => name.toLowerCase() === typed)?.[0] ?? typed.replace(/\s+/g, "-")
    void run("add", async () => {
      setKey((await api<{ key: string }>("POST", "/api/devices", { name: f.name, platform })).key)
      onAdded()
    })
  }
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(key)
      toast.success("Copied.")
    } catch {
      // Browsers only allow this over HTTPS: select the key instead.
      const input = document.getElementById("key") as HTMLInputElement
      input.focus()
      input.select()
      toast.info("Press Ctrl+C to copy the key.")
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        {key ? (
          <>
            <DialogHeader>
              <DialogTitle>Console key</DialogTitle>
              <DialogDescription>Enter this address and key in the homebrew. The key is shown only once.</DialogDescription>
            </DialogHeader>
            <Field id="address" label="Address" readOnly value={location.origin} className="font-mono" />
            <Field id="key" label="Key">
              <div className="flex gap-2">
                <Input id="key" readOnly value={key} className="font-mono" onFocus={(e) => e.target.select()} />
                <IconButton icon={Copy} label="Copy the key" tip="Copy" variant="outline" onClick={copy} />
              </div>
            </Field>
            <DialogFooter>
              <Button onClick={onClose}>Done</Button>
            </DialogFooter>
          </>
        ) : (
          <form onSubmit={submit} className="grid gap-5">
            <DialogHeader>
              <DialogTitle>Add a console</DialogTitle>
              <DialogDescription className="sr-only">Name the console to get its key.</DialogDescription>
            </DialogHeader>
            <Field id="platform" name="platform" label="Console" list="platforms" placeholder="Xbox 360" autoComplete="off" maxLength={20} required />
            <datalist id="platforms">
              {knownPlatforms.map(([id, name]) => (
                <option key={id} value={name} />
              ))}
            </datalist>
            <Field id="name" name="name" label="Name" placeholder="Living room" autoComplete="off" maxLength={60} required />
            <DialogFooter>
              <Button disabled={!!busy}>Create key</Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  )
}

function SourceCard({ source, onSaved }: { source: Source; onSaved: () => void }) {
  const [editing, setEditing] = useState(false)
  return (
    <Panel aria-label={source.name} className="flex items-center gap-4 px-6 py-5">
      <Gamepad2 className="size-5 flex-none" aria-hidden />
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
      const all = await api<Found[]>("POST", `/api/sources/${source.id}/find`)
      setFound(all)
      if (all.length === 1) set(key, all[0].value)
    })
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (await run("save", () => api("PUT", `/api/sources/${source.id}`, values), `The saves on your ${source.name} will be backed up.`)) {
      onSaved()
      onClose()
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <form onSubmit={submit} className="grid gap-5">
          <DialogHeader>
            <DialogTitle>Connect your {source.name}</DialogTitle>
            <DialogDescription>{source.help}</DialogDescription>
          </DialogHeader>
          {fields.map((f) => {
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
