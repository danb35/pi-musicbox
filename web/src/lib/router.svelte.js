// Hash routing (#/music, #/schedules/3): no server-side routes needed.
function parse() {
  const parts = (location.hash.replace(/^#\/?/, '') || 'home').split('/')
  return { page: parts[0], arg: parts.slice(1).map(decodeURIComponent).join('/') || null }
}

export const route = $state(parse())
addEventListener('hashchange', () => Object.assign(route, parse()))

export function go(path) { location.hash = '#/' + path }
