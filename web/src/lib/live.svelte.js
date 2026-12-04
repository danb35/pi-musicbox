// Live device status from /api/events (SSE), shared by every page.
// `live.status` is the latest snapshot; `live.connected` says whether the
// stream is up.
//
// Reconnecting is done here, not left to EventSource: browsers stop trying
// for good after some errors, and which ones varies, so a page could stay
// stuck after the music box had been off.

export const live = $state({ status: null, connected: false, changes: 0 })

const RETRY = 3000 // after an error
const ANSWER = 20000 // give up on an attempt that hasn't answered
const SILENT = 60000 // the server pings every 25 s; longer means it's gone

let es
let heard = 0 // when this stream was opened or last said something
let retry

function open() {
  clearTimeout(retry)
  es?.close()
  live.connected = false
  heard = Date.now()
  es = new EventSource('/api/events')
  es.addEventListener('status', (e) => {
    heard = Date.now()
    live.status = JSON.parse(e.data)
    live.connected = true
    live.changes++ // lets pages refetch lists when anything changes
  })
  es.addEventListener('ping', () => { heard = Date.now() })
  es.onerror = () => {
    es.close()
    live.connected = false
    clearTimeout(retry)
    retry = setTimeout(open, RETRY)
  }
}

// A connection can also die without an error, when the box loses power or
// the phone sleeps.
function check() {
  if (Date.now() - heard > (live.connected ? SILENT : ANSWER)) open()
}

export function connect() {
  if (es) return
  open()
  setInterval(check, 5000)
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) return
    // Timers run slowly in a hidden page, so don't wait for the retry.
    if (es.readyState === EventSource.CLOSED) open()
    else check()
  })
}
