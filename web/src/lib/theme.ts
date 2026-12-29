import { useEffect, useState } from "react"

export const themes = [
  { id: "neutral", name: "Neutral", color: "#737373" },
  { id: "blue", name: "PlayStation blue", color: "#0070d1" },
  { id: "green", name: "Green", color: "#22a559" },
] as const

type Theme = (typeof themes)[number]["id"]
type Mode = "light" | "dark" | "system"

const system = matchMedia("(prefers-color-scheme: dark)")

function read(): { theme: Theme; mode: Mode } {
  const theme = localStorage.getItem("theme")
  const mode = localStorage.getItem("mode")
  return {
    theme: themes.find((t) => t.id === theme)?.id ?? "neutral",
    mode: mode === "light" || mode === "dark" ? mode : "system",
  }
}

export function applyTheme({ theme, mode } = read()) {
  document.documentElement.dataset.theme = theme
  document.documentElement.classList.toggle("dark", mode === "dark" || (mode === "system" && system.matches))
}

export function useTheme() {
  const [value, setValue] = useState(read)
  useEffect(() => {
    localStorage.setItem("theme", value.theme)
    localStorage.setItem("mode", value.mode)
    const apply = () => applyTheme(value)
    apply()
    system.addEventListener("change", apply)
    return () => system.removeEventListener("change", apply)
  }, [value])
  return {
    ...value,
    setTheme: (theme: Theme) => setValue((v) => ({ ...v, theme })),
    setMode: (mode: Mode) => setValue((v) => ({ ...v, mode })),
  }
}
