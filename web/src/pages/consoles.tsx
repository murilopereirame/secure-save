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
import { api, useApi, type Device } from "@/lib/api"
import { knownPlatforms, platformName, whenInText } from "@/lib/format"

export function Consoles({ ps5upload }: { ps5upload: boolean }) {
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
        {ps5upload && <Ps5 />}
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
            {ps5upload ? "Add other consoles here. Each gets its own key for sending its saves." : "Add a console to get a key. Its homebrew uses the key to send its saves here."}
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

type Ps5Status = { online: boolean; console: string; interval: number; error: string | null }
type Found = { ip: string; hostname: string; likely_ps5: boolean; payload_port_open: boolean }

function Ps5() {
  const { data, error, reload } = useApi<Ps5Status>("/api/ps5upload", 15000)
  const [editing, setEditing] = useState(false)
  return (
    <Panel aria-label="PlayStation 5" className="flex items-center gap-4 px-6 py-5">
      <Gamepad2 className="size-5 flex-none" aria-hidden />
      <div className="min-w-0 flex-1">
        <h2 className="text-base font-semibold">PlayStation 5</h2>
        {data && (
          <p className="text-muted-foreground">
            {data.console ? `${data.console}, through ps5upload${data.interval ? `, every ${data.interval} minutes` : ""}` : "Not connected yet"}
          </p>
        )}
        <Problem>{error ?? (data?.error && (data.online ? data.error : `ps5upload can't be reached: ${data.error}`))}</Problem>
      </div>
      {data && <IconButton icon={data.console ? Pencil : Plus} label={data.console ? "Change" : "Connect your PS5"} variant="outline" onClick={() => setEditing(true)} />}
      {editing && data && <Ps5Form status={data} onClose={() => setEditing(false)} onSaved={reload} />}
    </Panel>
  )
}

function Ps5Form({ status, onClose, onSaved }: { status: Ps5Status; onClose: () => void; onSaved: () => void }) {
  const [address, setAddress] = useState(status.console)
  const [found, setFound] = useState<Found[]>()
  const { busy, run } = useAction()

  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const interval = Number(new FormData(e.currentTarget).get("interval"))
    if (await run("save", () => api("PUT", "/api/ps5upload", { console: address, interval }), "Your PS5's saves will be backed up.")) {
      onSaved()
      onClose()
    }
  }
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <form onSubmit={submit} className="grid gap-5">
          <DialogHeader>
            <DialogTitle>Connect your PS5</DialogTitle>
            <DialogDescription>Turn the PS5 on, with the ps5upload payload running on it.</DialogDescription>
          </DialogHeader>
          <Field id="address" label="Address">
            <div className="flex gap-2">
              <Input id="address" value={address} placeholder="192.168.1.50" inputMode="decimal" autoComplete="off" required onChange={(e) => setAddress(e.target.value)} />
              <IconButton
                icon={Radar}
                label="Find it on the network"
                variant="outline"
                busy={busy === "find"}
                onClick={() =>
                  run("find", async () => {
                    const all = await api<Found[]>("POST", "/api/ps5upload/discover")
                    const likely = all.filter((f) => f.likely_ps5 || f.payload_port_open)
                    setFound(likely)
                    if (likely.length === 1) setAddress(likely[0].ip)
                  })
                }
              />
            </div>
          </Field>
          {found?.length === 0 && <p className="text-muted-foreground">No PS5 answered. You can find its address on the PS5 under Settings, Network, Connection Status.</p>}
          {!!found?.length && (
            <div className="flex flex-wrap gap-2">
              {found.map((f) => (
                <Button key={f.ip} type="button" variant={f.ip === address ? "secondary" : "outline"} aria-pressed={f.ip === address} onClick={() => setAddress(f.ip)}>
                  {f.hostname ? `${f.hostname} (${f.ip})` : f.ip}
                </Button>
              ))}
            </div>
          )}
          <Field id="interval" name="interval" type="number" label="Look for new saves every (minutes)" min={5} max={1440} defaultValue={status.interval || 10} required />
          <DialogFooter>
            <Button disabled={!!busy}>Connect</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
