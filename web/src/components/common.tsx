import { Gamepad2, Loader2, type LucideIcon } from "lucide-react"
import { useState, type ComponentProps, type ReactNode } from "react"
import { toast } from "sonner"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { problem, type Game } from "@/lib/api"
import { cn } from "@/lib/utils"

/** A button that is only an icon, with its name for screen readers and on hover. */
export function IconButton({
  icon: Icon,
  label,
  tip = label,
  side,
  busy,
  variant = "ghost",
  ...props
}: Omit<ComponentProps<typeof Button>, "children"> & {
  icon: LucideIcon
  label: string
  tip?: string
  side?: "right" | "bottom"
  busy?: boolean
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button type="button" size="icon" variant={variant} aria-label={label} disabled={busy} {...props}>
          {busy ? <Loader2 className="animate-spin" /> : <Icon />}
        </Button>
      </TooltipTrigger>
      <TooltipContent side={side} sideOffset={4}>
        {tip}
      </TooltipContent>
    </Tooltip>
  )
}

export function Field({
  label,
  hint,
  id,
  children,
  ...props
}: ComponentProps<typeof Input> & { label: string; hint?: ReactNode; id: string }) {
  return (
    <div className="grid gap-2">
      <Label htmlFor={id}>{label}</Label>
      {children ?? <Input id={id} aria-describedby={hint ? `${id}-hint` : undefined} {...props} />}
      {hint && (
        <p id={`${id}-hint`} className="text-[13px] whitespace-pre-line text-muted-foreground">
          {hint}
        </p>
      )}
    </div>
  )
}

export function Problem({ children }: { children?: ReactNode }) {
  return children ? (
    <p role="alert" className="text-destructive">
      {children}
    </p>
  ) : null
}

export function Loading({ error }: { error?: string }) {
  if (error) return <Problem>{error}</Problem>
  return <Loader2 className="mx-auto mt-16 size-6 animate-spin text-muted-foreground" aria-label="Loading" />
}

export function Panel({ className, ...props }: ComponentProps<"section">) {
  return <section className={cn("rounded-xl border bg-card", className)} {...props} />
}

export function Cover({ game, className }: { game: Pick<Game, "platform" | "id" | "cover">; className?: string }) {
  const [broken, setBroken] = useState(false)
  const box = cn("aspect-square w-full rounded-[10px] bg-accent object-cover", className)
  if (!game.cover || broken) {
    return (
      <span className={cn(box, "flex items-center justify-center")}>
        <Gamepad2 className="size-1/3 text-muted-foreground" strokeWidth={1.25} aria-hidden />
      </span>
    )
  }
  return <img className={box} src={`/api/covers/${game.platform}/${game.id}`} alt="" loading="lazy" onError={() => setBroken(true)} />
}

/** Runs one action at a time and shows its failure as a toast. */
export function useAction() {
  const [busy, setBusy] = useState("")
  const run = async (name: string, action: () => Promise<unknown>, success?: string) => {
    setBusy(name)
    try {
      await action()
      if (success) toast.success(success)
      return true
    } catch (e) {
      toast.error(problem(e))
      return false
    } finally {
      setBusy("")
    }
  }
  return { busy, run }
}
