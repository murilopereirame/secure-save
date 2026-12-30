import { ArrowLeft, Download, RotateCcw } from "lucide-react"
import { useEffect, useState } from "react"
import { Cover, IconButton, Loading, Panel, useAction } from "@/components/common"
import {
  AlertDialog,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { api, useApi, type Game, type Version } from "@/lib/api"
import { size, when } from "@/lib/format"

export function GamePage({ platform, id, stamp, busy: working }: { platform: string; id: string; stamp: string; busy: boolean }) {
  const { data, error, reload } = useApi<{ game: Game; versions: Version[] }>(`/api/games/${platform}/${id}`)
  const [asking, setAsking] = useState<Version>()
  const { busy, run } = useAction()
  useEffect(() => void reload(), [stamp, reload])
  if (!data) return <Loading error={error} />

  const { game, versions } = data
  const slots = versions.some((v) => v.profile_name) || new Set(versions.map((v) => `${v.profile}/${v.source === "device" ? v.file : ""}`)).size > 1
  const seen = new Set<string>()
  const console_ = game.platform_name

  const restore = async () => {
    const v = asking!
    if (await run("restore", () => api("POST", `/api/versions/${v.id}/restore`), `Restored to your ${console_}. The save it replaced was backed up first.`)) setAsking(undefined)
  }

  return (
    <>
      <div className="mb-6 flex items-center gap-4">
        <IconButton icon={ArrowLeft} label="Back to saves" onClick={() => (location.hash = "/")} />
        <Cover game={game} className="size-18 flex-none" />
        <div className="min-w-0">
          <h1 className="leading-tight break-words">{game.name}</h1>
          <p className="mt-1 text-muted-foreground">
            {console_}, {game.id}
          </p>
        </div>
      </div>
      <Panel className="overflow-hidden">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead className="px-4">Version</TableHead>
              {slots && <TableHead className="px-4">Profile</TableHead>}
              <TableHead className="px-4">Size</TableHead>
              <TableHead className="px-4">Uploaded</TableHead>
              <TableHead>
                <span className="sr-only">Actions</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {versions.map((v) => {
              const slot = `${v.profile}/${v.source === "device" ? v.file : ""}`
              const latest = !seen.has(slot)
              seen.add(slot)
              const date = when(v.saved)
              return (
                <TableRow key={v.id}>
                  <TableCell className="px-4 font-medium">
                    {date}
                    {latest && (
                      <Badge variant="secondary" className="ml-2.5">
                        Latest
                      </Badge>
                    )}
                  </TableCell>
                  {slots && (
                    <TableCell className="px-4 text-muted-foreground">
                      {v.profile_name || v.profile}
                      {v.source === "device" && `, ${v.file}`}
                    </TableCell>
                  )}
                  <TableCell className="px-4 text-muted-foreground">{size(v.size)}</TableCell>
                  <TableCell className="px-4 text-muted-foreground">{size(v.added)}</TableCell>
                  <TableCell className="px-4">
                    <div className="flex justify-end gap-1">
                      <Button asChild variant="ghost" size="icon" title="Download">
                        <a href={`/api/versions/${v.id}/download`} download aria-label={`Download the save from ${date}`}>
                          <Download />
                        </a>
                      </Button>
                      {v.restorable && (
                        <IconButton
                          icon={RotateCcw}
                          label={`Restore the save from ${date}`}
                          tip={`Restore to ${console_}`}
                          disabled={working}
                          onClick={() => setAsking(v)}
                        />
                      )}
                    </div>
                  </TableCell>
                </TableRow>
              )
            })}
          </TableBody>
        </Table>
      </Panel>
      {versions.length === 0 && <p className="mt-4 text-muted-foreground">The first version is on its way.</p>}
      <AlertDialog open={!!asking} onOpenChange={(open) => !open && !busy && setAsking(undefined)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Restore {asking && when(asking.saved)}?</AlertDialogTitle>
            <AlertDialogDescription>
              This replaces the save on your {console_}. The current one is backed up first. Close the game before you continue.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={!!busy}>Cancel</AlertDialogCancel>
            <Button disabled={!!busy} onClick={restore}>
              {busy ? "Restoring" : "Restore"}
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}
