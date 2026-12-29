import { Copy, Gamepad2, Plus, Trash2 } from "lucide-react"
import { useState, type FormEvent } from "react"
import { toast } from "sonner"
import { Field, IconButton, Loading, Panel, useAction } from "@/components/common"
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
import { api, useApi, type Device, type Platform } from "@/lib/api"
import { whenInText } from "@/lib/format"

export function Consoles() {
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
        {devices.map((d) => (
          <Panel key={d.id} aria-label={d.name} className="flex items-center gap-4 px-6 py-5">
            <Gamepad2 className="size-5 flex-none" aria-hidden />
            <div className="min-w-0 flex-1">
              <h2 className="text-base font-semibold break-words">{d.name}</h2>
              <p className="text-muted-foreground">
                {d.platform_name}, {d.last_seen ? `last seen ${whenInText(d.last_seen)}` : "not seen yet"}
              </p>
            </div>
            <IconButton icon={Trash2} label={`Remove ${d.name}`} tip="Remove" onClick={() => setRemoving(d)} />
          </Panel>
        ))}
        {devices.length === 0 && (
          <p className="text-muted-foreground">Add a console to get a key. Its homebrew uses the key to send its saves here.</p>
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
  const { data: platforms } = useApi<Platform[]>("/api/platforms")
  const { busy, run } = useAction()

  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const f = Object.fromEntries(new FormData(e.currentTarget)) as Record<string, string>
    void run("add", async () => {
      setKey((await api<{ key: string }>("POST", "/api/devices", f)).key)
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
            <Field id="platform" name="platform" label="Console" list="platforms" placeholder="Xbox 360" autoComplete="off" maxLength={40} required />
            <datalist id="platforms">
              {platforms?.map(({ id, name }) => (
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
