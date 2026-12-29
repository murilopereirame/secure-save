import { useState, type FormEvent } from "react"
import { Field, Problem } from "@/components/common"
import { Logo } from "@/components/logo"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader } from "@/components/ui/card"
import { api, problem } from "@/lib/api"

export function SignIn({ setup, onDone }: { setup: boolean; onDone: () => void }) {
  const [error, setError] = useState("")
  const [busy, setBusy] = useState(false)

  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const f = Object.fromEntries(new FormData(e.currentTarget)) as Record<string, string>
    if (setup && f.password !== f.again) return setError("The two passwords are different.")
    delete f.again
    setBusy(true)
    setError("")
    try {
      await api("POST", setup ? "/api/setup" : "/api/login", f)
      onDone()
    } catch (e) {
      setError(problem(e))
      setBusy(false)
    }
  }

  return (
    <main className="flex min-h-screen items-center justify-center p-4">
      <Card className="w-full max-w-sm">
        <CardHeader>
          <Logo className="mb-2 size-12" />
          <h1 className="text-xl">{setup ? "Create your account" : "Secure Save"}</h1>
          {setup && (
            <CardDescription>
              Find the setup code with <code className="text-foreground">docker compose logs app</code>
            </CardDescription>
          )}
        </CardHeader>
        <CardContent>
          <form onSubmit={submit} className="grid gap-5">
            {setup && <Field id="code" name="code" label="Setup code" autoComplete="off" required autoFocus />}
            <Field id="username" name="username" label="Username" autoComplete="username" required autoFocus={!setup} />
            <Field
              id="password"
              name="password"
              label="Password"
              type="password"
              autoComplete={setup ? "new-password" : "current-password"}
              minLength={setup ? 10 : undefined}
              hint={setup ? "At least 10 characters" : undefined}
              required
            />
            {setup && <Field id="again" name="again" label="Password again" type="password" autoComplete="new-password" required />}
            <Problem>{error}</Problem>
            <Button disabled={busy}>{setup ? "Create account" : "Sign in"}</Button>
          </form>
        </CardContent>
      </Card>
    </main>
  )
}
