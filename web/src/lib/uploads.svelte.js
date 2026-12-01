// A sequential upload queue with per-file progress, shared by the Music
// page and the playlist editor (DESIGN.md §7.3, §7.4).
import { upload } from './api.js'

export const ACCEPT = 'audio/*,.mp3,.m4a,.aac,.mp4,.flac,.ogg,.oga,.opus,.wav'
const EXTS = ['.mp3', '.m4a', '.aac', '.mp4', '.flac', '.ogg', '.oga', '.opus', '.wav']

// isAudio filters dropped files (folders and documents are skipped).
export const isAudio = (f) => f.type.startsWith('audio/') || EXTS.some((e) => f.name.toLowerCase().endsWith(e))

// hasFiles reports whether a drag carries files (not, say, selected text).
export const hasFiles = (e) => [...(e.dataTransfer?.types ?? [])].includes('Files')

// createUploader returns {items, add(files), clearDone()}. onUploaded(file)
// runs with the server's name for each file that made it.
export function createUploader(onUploaded = () => {}) {
  const state = $state({ items: [] })
  let running = false

  async function pump() {
    if (running) return
    running = true
    for (const item of state.items) {
      if (item.status !== 'waiting') continue
      item.status = 'uploading'
      try {
        const res = await upload(item.file, (p) => (item.progress = p))
        item.status = 'done'
        item.saved = res.file
        item.message = res.file !== item.name ? `saved as ${res.file}` : ''
        onUploaded(res.file)
      } catch (e) {
        item.status = 'error'
        item.message = e.message
      }
      item.file = null
    }
    running = false
  }

  return {
    get items() { return state.items },
    get busy() { return state.items.some((i) => i.status === 'waiting' || i.status === 'uploading') },
    add(files) {
      for (const f of files) {
        if (isAudio(f)) state.items.push({ name: f.name, file: f, progress: 0, status: 'waiting', message: '' })
        else state.items.push({ name: f.name, file: null, progress: 0, status: 'error', message: 'not an audio file' })
      }
      pump()
    },
    clearDone() { state.items = state.items.filter((i) => i.status === 'waiting' || i.status === 'uploading') },
  }
}
