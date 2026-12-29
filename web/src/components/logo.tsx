import type { ComponentProps } from "react"

/** The logo in the colors of the theme. public/icon.svg is the same drawing in blue. */
export function Logo(props: ComponentProps<"svg">) {
  return (
    <svg viewBox="0 0 64 64" aria-hidden {...props}>
      <rect width="64" height="64" rx="15" className="fill-primary" />
      <path
        d="M42.5 22.5a10.5 9 0 0 0-21 0V31H43a5 5 0 0 1 5 5v9a5 5 0 0 1-5 5H32"
        className="fill-none stroke-primary-foreground"
        strokeWidth="7.5"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <rect x="12.5" y="43.75" width="10" height="10" rx="2.5" className="fill-primary-foreground" />
    </svg>
  )
}
