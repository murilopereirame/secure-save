export function size(bytes: number) {
  const units = ["B", "KB", "MB", "GB", "TB"]
  let i = 0
  while (bytes >= 1000 && i < units.length - 1) {
    bytes /= 1000
    i++
  }
  return `${bytes.toLocaleString(undefined, { maximumFractionDigits: i > 1 ? 1 : 0 })} ${units[i]}`
}

export function when(iso: string) {
  const d = new Date(iso)
  const time = d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" })
  const day = (offset: number) => {
    const x = new Date()
    x.setDate(x.getDate() - offset)
    return x.toDateString() === d.toDateString()
  }
  if (day(0)) return `Today, ${time}`
  if (day(1)) return `Yesterday, ${time}`
  const year = d.getFullYear() === new Date().getFullYear() ? undefined : "numeric"
  return `${d.toLocaleDateString(undefined, { day: "numeric", month: "short", year })}, ${time}`
}

export function took(seconds: number) {
  if (seconds < 60) return `${seconds} s`
  if (seconds < 3600) return `${Math.floor(seconds / 60)} min ${seconds % 60} s`
  return `${Math.floor(seconds / 3600)} h ${Math.floor((seconds % 3600) / 60)} min`
}

export const count = (n: number, one: string, many = one + "s") => `${n.toLocaleString()} ${n === 1 ? one : many}`

/** The same, for the middle of a sentence. */
export const whenInText = (iso: string) => when(iso).replace(/^(Today|Yesterday)/, (s) => s.toLowerCase())
