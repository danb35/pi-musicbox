// Live device status from /api/events (SSE), shared by every page.
// `live.status` is the latest snapshot; `live.connected` says whether the
// stream is up. EventSource reconnects on its own after drops.

export const live = $state({ status: null, connected: false, changes: 0 })

let es
export function connect() {
  if (es) return
  es = new EventSource('/api/events')
  es.addEventListener('status', (e) => {
    live.status = JSON.parse(e.data)
    live.connected = true
    live.changes++ // lets pages refetch lists when anything changes
  })
  es.onerror = () => { live.connected = false }
}
