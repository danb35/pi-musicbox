// In-page confirmation dialogs. window.confirm() is silently disabled in
// captive-portal sign-in sheets (iOS, Android), where it returns false
// without showing anything (#21), so the UI never uses it.
//
//   if (!(await ask('Delete “x”?', { ok: 'Delete', danger: true }))) return

export const dialog = $state({ open: false, message: '', ok: 'OK', danger: false })

let resolver = null

export function ask(message, { ok = 'OK', danger = false } = {}) {
  if (resolver) resolver(false)
  Object.assign(dialog, { open: true, message, ok, danger })
  return new Promise((resolve) => (resolver = resolve))
}

export function answer(yes) {
  dialog.open = false
  const r = resolver
  resolver = null
  r?.(yes)
}
