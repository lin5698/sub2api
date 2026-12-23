// The selected key's catalog decides availability. Wildcards are routing rules, not model IDs.
export function isMediaModelId(value: unknown): value is string {
  return typeof value === 'string' && value.length > 0 && value === value.trim() && !/[\p{Cc}*]/u.test(value)
}

// Match the gateway's video_billing_resolution.go for the quote and the request.
export const videoDefaults = { duration: 8, resolution: '480p' } as const
