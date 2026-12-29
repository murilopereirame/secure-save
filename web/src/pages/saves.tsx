import { CircleCheck, Clock, Cloud, History, Joystick, Loader2, Search } from "lucide-react"
import { useEffect, useState } from "react"
import { Cover, Loading } from "@/components/common"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { useApi, type Game } from "@/lib/api"
import { count } from "@/lib/format"

const states = {
  stored: { label: "Backed up", icon: CircleCheck, className: "" },
  waiting: { label: "Waiting", icon: Clock, className: "" },
  uploading: { label: "Uploading", icon: Loader2, className: "animate-spin" },
}

export function Saves({ stamp, connected }: { stamp: string; connected: boolean }) {
  const { data: games, error, reload } = useApi<Game[]>("/api/games", 15000)
  const [query, setQuery] = useState("")
  const [platform, setPlatform] = useState("")
  useEffect(() => void reload(), [stamp, reload])

  if (!games) return <Loading error={error} />
  const platforms = [...new Map(games.map((g) => [g.platform, g.platform_name]))].sort((a, b) => a[1].localeCompare(b[1]))
  const q = query.trim().toLowerCase()
  const shown = games.filter((g) => (!platform || g.platform === platform) && `${g.name} ${g.id}`.toLowerCase().includes(q))

  return (
    <>
      <div className="mb-6 flex flex-wrap items-center gap-x-4 gap-y-3">
        <h1 className="mr-auto">Saves</h1>
        {platforms.length > 1 && (
          <div role="group" aria-label="Console" className="flex flex-wrap gap-1">
            {[["", "All"], ...platforms].map(([p, name]) => (
              <Button key={p} size="sm" variant={p === platform ? "secondary" : "ghost"} aria-pressed={p === platform} onClick={() => setPlatform(p)}>
                {name}
              </Button>
            ))}
          </div>
        )}
        {games.length > 0 && (
          <div className="relative w-full sm:w-70">
            <Search className="pointer-events-none absolute top-2.5 left-3 size-4 text-muted-foreground" aria-hidden />
            <Input type="search" aria-label="Find a game" className="pl-9" value={query} onChange={(e) => setQuery(e.target.value)} />
          </div>
        )}
      </div>
      {games.length === 0 ? (
        <Start connected={connected} />
      ) : shown.length === 0 ? (
        <p className="text-muted-foreground">No game matches that search.</p>
      ) : (
        <ul className="grid grid-cols-[repeat(auto-fill,minmax(min(180px,42%),1fr))] gap-x-5 gap-y-7">
          {shown.map((g) => {
            const s = states[g.status] ?? states.stored
            return (
              <li key={`${g.platform}/${g.id}`}>
                <a href={`#/game/${g.platform}/${g.id}`} className="group block rounded-[10px]">
                  <Cover game={g} className="transition-opacity group-hover:opacity-85" />
                  <span className="mt-2.5 block text-[15px] font-medium break-words underline-offset-4 group-hover:underline">{g.name}</span>
                  <span className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-muted-foreground">
                    <Badge variant="secondary">{g.platform_name}</Badge>
                    <span className="flex items-center gap-3">
                      <span className="flex items-center gap-1" title={count(g.versions, "version")}>
                        <History className="size-4" aria-hidden />
                        {g.versions}
                        <span className="sr-only">{g.versions === 1 ? "version" : "versions"}</span>
                      </span>
                      <span title={s.label}>
                        <s.icon className={`size-4 ${s.className}`} aria-label={s.label} />
                      </span>
                    </span>
                  </span>
                </a>
              </li>
            )
          })}
        </ul>
      )}
    </>
  )
}

function Start({ connected }: { connected: boolean }) {
  const Icon = connected ? Joystick : Cloud
  return (
    <div className="flex flex-col items-center gap-4 py-16 text-center">
      <Icon className="size-10 text-muted-foreground" strokeWidth={1.25} aria-hidden />
      <p className="max-w-sm text-muted-foreground">
        {connected ? "Your storage is ready. Add a console or connect a plugin to start backing up saves." : "Choose where your saves will be kept. They are encrypted before they leave your server."}
      </p>
      <div className="flex flex-wrap justify-center gap-2">
        <Button asChild>
          <a href={connected ? "#/consoles" : "#/storage"}>{connected ? "Add a console" : "Connect storage"}</a>
        </Button>
        {connected && (
          <Button asChild variant="outline">
            <a href="#/plugins">Connect a plugin</a>
          </Button>
        )}
      </div>
    </div>
  )
}
