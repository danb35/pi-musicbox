// PIN state for the UI (DESIGN.md §8.3). The API answers 401 with
// pin_required when a PIN is set and this phone isn't logged in; api.js
// then sets `needed`, and the PIN dialog appears.
export const auth = $state({ pinSet: false, authorized: true, needed: false })

export async function refreshAuth() {
  try {
    const r = await fetch('/api/auth')
    if (r.ok) {
      const j = await r.json()
      auth.pinSet = j.pin_set
      auth.authorized = j.authorized
    }
  } catch {}
}
