// Job arguments as people type them. Workers built on enviar read one string
// argument, "body", holding the JSON payload; the dashboard wraps and unwraps
// it so nobody has to type that envelope by hand.

type Args = Record<string, unknown>

export function isBodyWrapped(args: Args | null | undefined): args is { body: string } {
  return !!args && Object.keys(args).length === 1 && typeof args.body === 'string'
}

/** The text to show in the payload field for stored arguments. */
export function payloadText(args: Args | null | undefined): string {
  if (!args || Object.keys(args).length === 0) return ''
  if (isBodyWrapped(args)) {
    try {
      const inner = JSON.parse(args.body)
      if (inner && typeof inner === 'object' && Object.keys(inner).length === 0) return ''
      return JSON.stringify(inner, null, 2)
    } catch {
      // Not JSON: show it as it is stored.
      return args.body
    }
  }
  return JSON.stringify(args, null, 2)
}

export type BuiltArgs = { ok: true; args: Args | undefined } | { ok: false; error: string }

const invalid = 'The payload is not valid JSON. Check for a missing quote or comma, and use double quotes.'

/**
 * Turns the payload field into job arguments. An empty field is a job with no
 * payload: no arguments, or an empty body where workers expect one. `original`
 * is what a schedule being edited already stores, kept when untouched.
 */
export function buildArgs(text: string, wrapped: boolean, original?: Args | null): BuiltArgs {
  const trimmed = text.trim()
  if (original && Object.keys(original).length > 0 && trimmed === payloadText(original).trim()) {
    return { ok: true, args: original }
  }
  if (!trimmed) {
    return { ok: true, args: wrapped ? { body: '{}' } : undefined }
  }

  let parsed: unknown
  try {
    parsed = JSON.parse(trimmed)
  } catch {
    return { ok: false, error: invalid }
  }

  if (wrapped) {
    // Someone who typed the envelope themselves meant it.
    if (parsed && typeof parsed === 'object' && isBodyWrapped(parsed as Args)) return { ok: true, args: parsed as Args }
    return { ok: true, args: { body: JSON.stringify(parsed) } }
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    return { ok: false, error: 'The payload must be a JSON object, like {"days": 30}.' }
  }
  return { ok: true, args: parsed as Args }
}
