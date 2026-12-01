// Plain-language formatting (DESIGN.md §7.1). Times are shown in the
// music box's time zone, not the phone's.

export const EVENTS = {
  sunrise: 'sunrise',
  sunset: 'sunset',
  civil_dawn: 'dawn',
  civil_dusk: 'dusk',
}

export const DAYS = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun']
const DAY_NAMES = { mon: 'Mon', tue: 'Tue', wed: 'Wed', thu: 'Thu', fri: 'Fri', sat: 'Sat', sun: 'Sun' }
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']

// zone returns tz if the browser knows it, else undefined (the phone's own
// zone), so an odd name from the box can't stop pages rendering (issue #33).
const zones = new Map()
export function zone(tz) {
  if (!tz) return undefined
  if (!zones.has(tz)) {
    try {
      new Intl.DateTimeFormat([], { timeZone: tz })
      zones.set(tz, tz)
    } catch {
      zones.set(tz, undefined)
    }
  }
  return zones.get(tz)
}

export function fmtTime(iso, tz) {
  return new Date(iso).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit', timeZone: zone(tz) })
}

function ymd(d, tz) {
  return d.toLocaleDateString('en-CA', { timeZone: zone(tz) }) // YYYY-MM-DD
}

// "today", "tomorrow", or "Wed, Dec 3".
export function fmtDay(iso, tz, now = new Date()) {
  const d = new Date(iso)
  const today = ymd(now, tz)
  const tomorrow = ymd(new Date(now.getTime() + 864e5), tz)
  const day = ymd(d, tz)
  if (day === today) return 'today'
  if (day === tomorrow) return 'tomorrow'
  return d.toLocaleDateString([], { weekday: 'short', month: 'short', day: 'numeric', timeZone: zone(tz) })
}

export function fmtDate(ymdStr) {
  const [y, m, d] = ymdStr.split('-').map(Number)
  return new Date(Date.UTC(y, m - 1, d)).toLocaleDateString([], { weekday: 'short', month: 'short', day: 'numeric', timeZone: 'UTC' })
}

// Go duration string ("4h", "1h30m", "-15m", "30s") → seconds.
export function parseDur(s) {
  if (!s) return 0
  const sign = s.startsWith('-') ? -1 : 1
  let total = 0
  for (const [, n, u] of s.replace(/^[-+]/, '').matchAll(/([\d.]+)(h|ms|m|s)/g)) {
    total += Number(n) * { h: 3600, m: 60, s: 1, ms: 0.001 }[u]
  }
  return sign * total
}

// seconds → Go duration string.
export function toDur(sec) {
  const sign = sec < 0 ? '-' : ''
  sec = Math.round(Math.abs(sec))
  const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), s = sec % 60
  let out = (h ? h + 'h' : '') + (m ? m + 'm' : '') + (s ? s + 's' : '')
  return sign + (out || '0s')
}

// seconds → "4 hours", "1 hr 30 min", "15 min", "30 sec".
export function fmtDur(sec) {
  sec = Math.abs(Math.round(sec))
  const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), s = sec % 60
  if (h && !m) return h === 1 ? '1 hour' : `${h} hours`
  const parts = []
  if (h) parts.push(`${h} hr`)
  if (m) parts.push(`${m} min`)
  if (s && !h) parts.push(`${s} sec`)
  return parts.join(' ') || '0 min'
}

export function fmtSongTime(sec) {
  if (!sec && sec !== 0) return ''
  const m = Math.floor(sec / 60), s = Math.floor(sec % 60)
  return `${m}:${String(s).padStart(2, '0')}`
}

export function fmtBytes(n) {
  if (n >= 1e9) return (n / 1e9).toFixed(1) + ' GB'
  if (n >= 1e6) return Math.round(n / 1e6) + ' MB'
  return Math.max(1, Math.round(n / 1e3)) + ' KB'
}

function fmt12(at) {
  const [h, m] = at.split(':').map(Number)
  const d = new Date(Date.UTC(2000, 0, 1, h, m))
  return d.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit', timeZone: 'UTC' })
}

function fmtMonthDay(md) {
  const [m, d] = md.split('-').map(Number)
  return `${MONTHS[m - 1]} ${d}`
}

// "15 min before sunset", "at sunset", "at 5:00 PM".
export function describeStart(t) {
  if (t.kind === 'time') return `at ${fmt12(t.at)}`
  const off = parseDur(t.offset)
  const ev = EVENTS[t.event] || t.event
  if (!off) return `at ${ev}`
  return `${fmtDur(off)} ${off < 0 ? 'before' : 'after'} ${ev}`
}

export function describeStop(t) {
  switch (t.kind) {
    case 'duration': return `plays for ${fmtDur(parseDur(t.value))}`
    case 'end_of_playlist': return 'plays to the end of the playlist'
    default: return `plays until ${describeStart(t).replace(/^at /, '')}`
  }
}

export function describeDays(days) {
  if (!days || days.length === 7) return 'every day'
  const set = new Set(days)
  if (set.size === 5 && !set.has('sat') && !set.has('sun')) return 'on weekdays'
  if (set.size === 2 && set.has('sat') && set.has('sun')) return 'on weekends'
  return 'on ' + DAYS.filter((d) => set.has(d)).map((d) => DAY_NAMES[d]).join(', ')
}

// "Starts 15 min before sunset and plays for 4 hours, every day, Nov 25 – Jan 6."
export function describeSchedule(sc) {
  let s = `Starts ${describeStart(sc.start)} and ${describeStop(sc.stop)}, ${describeDays(sc.days)}`
  if (sc.date_range) s += `, ${fmtMonthDay(sc.date_range.from)} – ${fmtMonthDay(sc.date_range.to)}`
  return s + '.'
}
