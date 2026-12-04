// Restart and shut down (DESIGN.md §7.6). Both ask first, and throw if the
// music box refuses. App.svelte then shows GoingDown on every open page,
// from the status's going_down.
import { api } from './api.js'
import { ask } from './ask.svelte.js'
import { fmtDay, fmtTime } from './format.js'
import { live } from './live.svelte.js'

async function goDown(path, what) {
  await api.post(path)
  // Don't rely on the live stream to say so before the box goes away.
  if (live.status) live.status.going_down = what
}

export async function restart() {
  if (!(await ask('Restart the music box now? Music stops, and it’s back in a minute or two.', { ok: 'Restart' }))) return
  await goDown('/system/reboot', 'reboot')
}

// What turning the box off now means for the schedule.
function missed(st) {
  if (st?.reason === 'schedule' && st.window) return `\n\n“${st.window.name}” stops now, and no shows play until then.`
  const n = st?.next_show
  if (!n) return ''
  return `\n\nNo shows play until then. The next is “${n.name}”, ${fmtDay(n.start, st.timezone)} at ${fmtTime(n.start, st.timezone)}.`
}

export async function shutdown() {
  const msg = 'Shut down the music box?\n\nIt can’t be turned back on from here: it stays off until someone unplugs it and plugs it back in.' + missed(live.status)
  if (!(await ask(msg, { ok: 'Shut down', danger: true }))) return
  await goDown('/system/shutdown', 'shutdown')
}
