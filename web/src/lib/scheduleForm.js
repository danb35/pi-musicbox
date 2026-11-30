// Converts between the API's schedule JSON (DESIGN.md §6.1) and the flat
// form the sentence-style builder edits (§7.5).

import { DAYS, EVENTS, parseDur, toDur } from './format.js'

const SOLAR = Object.keys(EVENTS)

export function blankForm(playlist = '') {
  return {
    id: null,
    name: '',
    enabled: true,
    startMode: 'sunset', startAt: '17:00', startOff: 0, startDir: 'before',
    stopMode: 'duration', durH: 4, durM: 0, stopAt: '22:00', stopOff: 0, stopDir: 'after',
    useRange: false, fromM: 11, fromD: 25, toM: 1, toD: 6,
    daysMode: 'every', days: [...DAYS],
    playlist, shuffle: true, repeat: true, volume: 70,
    fadeIn: 30, fadeOut: 30,
    output: '', fallback: 'dac',
  }
}

function trigger(mode, at, off, dir) {
  if (mode === 'time') return { kind: 'time', at }
  const t = { kind: 'solar', event: mode }
  const sec = Math.round(Number(off) || 0) * 60
  if (sec) t.offset = toDur(dir === 'before' ? -sec : sec)
  return t
}

const md = (m, d) => `${String(m).padStart(2, '0')}-${String(d).padStart(2, '0')}`

export function toSchedule(f) {
  const sc = {
    name: f.name.trim() || 'Untitled',
    enabled: f.enabled,
    start: trigger(f.startMode, f.startAt, f.startOff, f.startDir),
    playlist: f.playlist,
    shuffle: f.shuffle,
    repeat: f.repeat,
    volume: Number(f.volume),
    fade_in: toDur(Number(f.fadeIn) || 0),
    fade_out: toDur(Number(f.fadeOut) || 0),
  }
  if (f.output) {
    sc.output = f.output
    if (f.fallback && f.fallback !== f.output) sc.fallback_output = f.fallback
  }
  if (f.stopMode === 'duration') sc.stop = { kind: 'duration', value: toDur((Number(f.durH) || 0) * 3600 + (Number(f.durM) || 0) * 60) }
  else if (f.stopMode === 'end_of_playlist') sc.stop = { kind: 'end_of_playlist' }
  else sc.stop = trigger(f.stopMode, f.stopAt, f.stopOff, f.stopDir)
  const days = { every: DAYS, weekdays: DAYS.slice(0, 5), weekends: DAYS.slice(5), custom: f.days }[f.daysMode]
  if (days.length && days.length < 7) sc.days = days
  if (f.useRange) sc.date_range = { from: md(f.fromM, f.fromD), to: md(f.toM, f.toD) }
  return sc
}

function fromTrigger(t, prefix, f) {
  if (t.kind === 'time') {
    f[prefix + 'Mode'] = 'time'
    f[prefix + 'At'] = t.at
  } else if (t.kind === 'solar') {
    f[prefix + 'Mode'] = t.event
    const off = parseDur(t.offset) / 60
    f[prefix + 'Off'] = Math.abs(off)
    f[prefix + 'Dir'] = off < 0 ? 'before' : 'after'
  }
}

export function fromSchedule(sc) {
  const f = blankForm(sc.playlist)
  Object.assign(f, {
    id: sc.id, name: sc.name, enabled: sc.enabled,
    shuffle: sc.shuffle, repeat: sc.repeat, volume: sc.volume,
    fadeIn: parseDur(sc.fade_in), fadeOut: parseDur(sc.fade_out),
    output: sc.output || '', fallback: sc.fallback_output || 'dac',
  })
  fromTrigger(sc.start, 'start', f)
  if (sc.stop.kind === 'duration') {
    const s = parseDur(sc.stop.value)
    f.stopMode = 'duration'
    f.durH = Math.floor(s / 3600)
    f.durM = Math.round((s % 3600) / 60)
  } else if (sc.stop.kind === 'end_of_playlist') {
    f.stopMode = 'end_of_playlist'
  } else {
    fromTrigger(sc.stop, 'stop', f)
  }
  const days = sc.days ?? DAYS
  f.days = [...days]
  f.daysMode = days.length === 7 ? 'every'
    : days.join() === DAYS.slice(0, 5).join() ? 'weekdays'
    : days.join() === DAYS.slice(5).join() ? 'weekends' : 'custom'
  if (sc.date_range) {
    f.useRange = true
    ;[f.fromM, f.fromD] = sc.date_range.from.split('-').map(Number)
    ;[f.toM, f.toD] = sc.date_range.to.split('-').map(Number)
  }
  return f
}

export { SOLAR }
