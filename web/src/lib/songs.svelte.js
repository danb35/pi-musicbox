// Shared bits for the song tables on Music and Playlists (desktop view).

// screen.wide is true on a desktop-sized window. Phones keep the simple
// two-line list; the tables, sortable headings and multi-select are only
// shown when there's room for them.
const query = typeof matchMedia === 'function' ? matchMedia('(min-width: 800px)') : null
export const screen = $state({ wide: query?.matches ?? false })
query?.addEventListener('change', (e) => (screen.wide = e.matches))

// The title shown for a song: its tag, else the file name.
export const songTitle = (s) => s?.title || (s?.file ?? '').split('/').pop().replace(/\.[^.]+$/, '')

export const COLUMNS = [
  { key: 'title', label: 'Title' },
  { key: 'artist', label: 'Artist' },
  { key: 'album', label: 'Album' },
  { key: 'duration', label: 'Time', num: true },
]

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })

// sortSongs returns songs ordered by key (dir 1 = ascending, -1 =
// descending). Songs missing the field go last either way; ties keep their
// order.
export function sortSongs(songs, key, dir = 1) {
  if (!key) return songs
  const val = (s) => (key === 'title' ? songTitle(s) : s?.[key])
  return songs
    .map((s, i) => [s, i])
    .sort(([a, i], [b, j]) => {
      const x = val(a), y = val(b)
      const ex = x === undefined || x === null || x === '', ey = y === undefined || y === null || y === ''
      if (ex || ey) return ex === ey ? i - j : ex ? 1 : -1
      const c = key === 'duration' ? x - y : collator.compare(String(x), String(y))
      return c ? c * dir : i - j
    })
    .map(([s]) => s)
}

// nextSort is the sort after clicking key's heading: ascending first, then
// descending.
export function nextSort(sort, key) {
  return sort.key === key ? { key, dir: -sort.dir } : { key, dir: 1 }
}
