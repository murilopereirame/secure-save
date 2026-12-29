import { CircleAlert, CircleCheck, CircleMinus, Clock, Loader2 } from "lucide-react"
import { useEffect } from "react"
import { Loading, Panel } from "@/components/common"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { useApi, type Game, type Run, type Status } from "@/lib/api"
import { platformName, size, took, when } from "@/lib/format"

const steps = {
  waiting: { label: "Waiting", icon: Clock, className: "text-muted-foreground" },
  uploading: { label: "Uploading", icon: Loader2, className: "animate-spin" },
  done: { label: "Done", icon: CircleCheck, className: "" },
}

export function Activity({ status, stamp }: { status?: Status; stamp: string }) {
  const { data: runs, error, reload } = useApi<Run[]>("/api/activity")
  const { data: games } = useApi<Game[]>("/api/games")
  useEffect(() => void reload(), [stamp, reload])
  if (!runs) return <Loading error={error} />
  const queue = status?.phase === "uploading" ? (status.queue ?? []) : []

  return (
    <>
      <h1 className="mb-6">Activity</h1>
      {queue.length > 0 && (
        <Panel aria-label="Running now" className="mb-6 py-1.5">
          <ul>
            {queue.map((q, i) => {
              const s = steps[q.state]
              return (
                <li key={i} className="flex items-center gap-3 px-4 py-2.5">
                  <s.icon className={`size-4 ${s.className}`} aria-label={s.label} />
                  <span className="min-w-0 flex-1 truncate font-medium">
                    {games?.find((g) => g.platform === q.platform && g.id === q.game)?.name ?? q.game}
                  </span>
                  <span className="text-muted-foreground">{platformName(q.platform)}</span>
                </li>
              )
            })}
          </ul>
        </Panel>
      )}
      {runs.length === 0 ? (
        <p className="text-muted-foreground">Backups will be listed here.</p>
      ) : (
        <Panel className="overflow-hidden">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="px-4">Backup</TableHead>
                <TableHead className="px-4">Saves</TableHead>
                <TableHead className="px-4">Uploaded</TableHead>
                <TableHead className="px-4">Took</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {runs.map((r) => {
                const [Icon, label] = r.error ? [CircleAlert, "Failed"] : r.saves ? [CircleCheck, "Finished"] : [CircleMinus, "Nothing new"]
                return (
                  <TableRow key={r.started}>
                    <TableCell className="px-4">
                      <div className="flex items-start gap-3">
                        <Icon className={`mt-0.5 size-4 flex-none ${r.error ? "text-destructive" : ""}`} aria-label={label} />
                        <div>
                          <span className="font-medium">{when(r.started)}</span>
                          {r.error && <p className="max-w-lg whitespace-normal text-destructive">{r.error}</p>}
                        </div>
                      </div>
                    </TableCell>
                    <TableCell className="px-4">{r.saves}</TableCell>
                    <TableCell className="px-4">{size(r.uploaded)}</TableCell>
                    <TableCell className="px-4">{took(r.seconds)}</TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
        </Panel>
      )}
    </>
  )
}
