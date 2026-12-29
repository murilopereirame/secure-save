import {
  Activity as ActivityIcon,
  Check,
  CircleAlert,
  CircleCheck,
  Cloud,
  CloudUpload,
  Gamepad2,
  Joystick,
  Loader2,
  LogOut,
  Monitor,
  Moon,
  Palette,
  Puzzle,
  Sun,
} from "lucide-react"
import { useCallback, useEffect, useState } from "react"
import { IconButton, Loading, useAction } from "@/components/common"
import { Logo } from "@/components/logo"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Progress } from "@/components/ui/progress"
import { Toaster } from "@/components/ui/sonner"
import { TooltipProvider } from "@/components/ui/tooltip"
import { api, useApi, type Session, type Status } from "@/lib/api"
import { count, whenInText } from "@/lib/format"
import { themes, useTheme } from "@/lib/theme"
import { cn } from "@/lib/utils"
import { Activity } from "@/pages/activity"
import { Consoles } from "@/pages/consoles"
import { GamePage } from "@/pages/game"
import { Plugins } from "@/pages/plugins"
import { Saves } from "@/pages/saves"
import { SignIn } from "@/pages/sign-in"
import { Storage } from "@/pages/storage"

const nav = [
  { path: "", label: "Saves", icon: Gamepad2 },
  { path: "activity", label: "Activity", icon: ActivityIcon },
  { path: "consoles", label: "Consoles", icon: Joystick },
  { path: "plugins", label: "Plugins", icon: Puzzle },
  { path: "storage", label: "Cloud storage", icon: Cloud },
]

function useRoute() {
  const read = () => location.hash.replace(/^#\/?/, "").split("/")
  const [route, setRoute] = useState(read)
  useEffect(() => {
    const change = () => {
      setRoute(read())
      scrollTo(0, 0)
    }
    addEventListener("hashchange", change)
    return () => removeEventListener("hashchange", change)
  }, [])
  return route
}

export function App() {
  const { data: session, error, reload } = useApi<Session>("/api/session")
  useEffect(() => {
    addEventListener("signed-out", reload)
    return () => removeEventListener("signed-out", reload)
  }, [reload])
  return (
    <TooltipProvider delayDuration={200}>
      {!session ? (
        <Loading error={error} />
      ) : session.state === "signed_in" ? (
        <Shell onSignOut={reload} />
      ) : (
        <SignIn key={session.state} setup={session.state === "setup"} onDone={reload} />
      )}
      <Toaster position="bottom-right" />
    </TooltipProvider>
  )
}

function Shell({ onSignOut }: { onSignOut: () => void }) {
  const [page, a, b] = useRoute()
  const [fast, setFast] = useState(true)
  const { data: status, error, reload } = useApi<Status>("/api/status", fast ? 1500 : 10000)
  const busy = !!status && status.phase !== "idle"
  useEffect(() => setFast(busy), [busy])
  // Pages load again when this changes: a run began or ended, or a save was stored.
  const stamp = `${status?.phase}-${status?.last_run}-${status?.queue?.filter((q) => q.state === "done").length}`

  return (
    <div className="flex min-h-screen">
      <nav aria-label="Main" className="sticky top-0 flex h-screen w-14 flex-none flex-col items-center gap-1 border-r bg-sidebar py-2.5">
        <a href="#/" aria-label="Secure Save" title="Secure Save" className="mb-2 rounded-md">
          <Logo className="size-9" />
        </a>
        {nav.map((n) => {
          const on = n.path === page || (page === "game" && n.path === "")
          return (
            <IconButton
              key={n.path}
              icon={n.icon}
              label={n.label}
              side="right"
              aria-current={on ? "page" : undefined}
              className={cn("[&_svg]:size-5!", on ? "bg-accent" : "text-muted-foreground")}
              onClick={() => (location.hash = `/${n.path}`)}
            />
          )
        })}
        <ThemeMenu />
        <IconButton
          icon={LogOut}
          label="Sign out"
          side="right"
          className="text-muted-foreground [&_svg]:size-5!"
          onClick={() => void api("POST", "/api/logout").finally(onSignOut)}
        />
      </nav>
      <div className="min-w-0 flex-1">
        <StatusBar status={status} error={error} onChange={reload} />
        <main className="mx-auto max-w-[1200px] p-4 sm:p-6">
          {page === "game" && a && b ? (
            <GamePage platform={a} id={b} stamp={stamp} busy={busy} />
          ) : page === "activity" ? (
            <Activity status={status} stamp={stamp} />
          ) : page === "consoles" ? (
            <Consoles />
          ) : page === "plugins" ? (
            <Plugins />
          ) : page === "storage" ? (
            <Storage status={status} stamp={stamp} onChange={reload} />
          ) : (
            <Saves stamp={stamp} connected={!status || !!status.storage} />
          )}
        </main>
      </div>
    </div>
  )
}

function StatusBar({ status, error, onChange }: { status?: Status; error?: string; onChange: () => Promise<void> }) {
  const { busy, run } = useAction()
  const start = useCallback(() => run("backup", () => api("POST", "/api/backup").then(onChange)), [run, onChange])
  if (!status) return <div className="flex min-h-14 items-center border-b px-6 text-destructive">{error}</div>

  const queue = status.queue ?? []
  const left = queue.filter((q) => q.state !== "done").length
  const running = status.phase !== "idle"
  const failed = !running && (error || status.error)
  const [title, detail] = failed
    ? ["Something went wrong", failed]
    : {
        idle: status.storage
          ? ["Up to date", status.last_run ? `Last backup ${whenInText(status.last_run)}` : ""]
          : ["No storage yet", ""],
        collecting: ["Looking for new saves", ""],
        uploading: ["Backing up", `${count(left, "save")} left`],
        moving: [`Copying to ${status.target}`, ""],
        restoring: ["Restoring", ""],
      }[status.phase]
  const Icon = running ? Loader2 : failed ? CircleAlert : status.storage ? CircleCheck : Cloud

  return (
    <section aria-label="Backup status" className="flex min-h-14 items-center gap-4 border-b px-4 py-2 sm:px-6">
      <Icon className={cn("size-4 flex-none", running && "animate-spin", failed && "text-destructive")} aria-hidden />
      <div className="flex min-w-0 flex-1 flex-wrap gap-x-3">
        <span className="font-medium">{title}</span>
        <span className="min-w-0 break-words text-muted-foreground">{detail}</span>
      </div>
      {running && status.phase !== "restoring" && status.phase !== "collecting" && (
        <div className="flex w-2/5 max-w-80 flex-none items-center gap-3">
          <Progress value={status.percent} aria-label="Progress" />
          <span className="w-9 text-right tabular-nums">{status.percent}%</span>
        </div>
      )}
      {!running && status.storage && (
        <IconButton icon={CloudUpload} label="Back up now" variant="default" busy={!!busy} onClick={start} />
      )}
    </section>
  )
}

function ThemeMenu() {
  const { theme, mode, setTheme, setMode } = useTheme()
  const modes = [
    { id: "light", name: "Light", icon: Sun },
    { id: "dark", name: "Dark", icon: Moon },
    { id: "system", name: "Same as this device", icon: Monitor },
  ] as const
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon" aria-label="Theme" title="Theme" className="mt-auto text-muted-foreground [&_svg]:size-5!">
          <Palette />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent side="right" align="end" className="w-52">
        {themes.map((t) => (
          <DropdownMenuItem key={t.id} role="menuitemradio" aria-checked={t.id === theme} onSelect={(e) => (e.preventDefault(), setTheme(t.id))}>
            <span className="size-4 rounded-full border" style={{ background: t.color }} />
            {t.name}
            {t.id === theme && <Check className="ml-auto" />}
          </DropdownMenuItem>
        ))}
        <DropdownMenuSeparator />
        <div className="flex gap-1">
          {modes.map((m) => (
            <DropdownMenuItem
              key={m.id}
              role="menuitemradio"
              aria-checked={m.id === mode}
              aria-label={m.name}
              title={m.name}
              className={cn("h-9 flex-1 justify-center", m.id === mode && "bg-accent")}
              onSelect={(e) => (e.preventDefault(), setMode(m.id))}
            >
              <m.icon />
            </DropdownMenuItem>
          ))}
        </div>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
