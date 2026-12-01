// Thin wrapper over the musicboxd API (DESIGN.md §5.4).
import { auth } from './auth.svelte.js'

export class ApiError extends Error {
  constructor(status, message, body) {
    super(message)
    this.status = status
    this.body = body
  }
}

async function request(method, path, body) {
  const opts = { method, headers: {} }
  if (body !== undefined) {
    opts.headers['Content-Type'] = 'application/json'
    opts.body = JSON.stringify(body)
  }
  let res
  try {
    res = await fetch('/api' + path, opts)
  } catch {
    throw new ApiError(0, "Can't reach the music box. Check you're on the same Wi-Fi.")
  }
  if (res.status === 204) return null
  const data = await res.json().catch(() => null)
  if (res.status === 401 && data?.pin_required) {
    auth.authorized = false
    auth.needed = true
    // The PIN dialog explains; an empty message keeps pages from also
    // showing an error banner that would outlive the unlock.
    throw new ApiError(401, '', data)
  }
  if (!res.ok) throw new ApiError(res.status, data?.error || `Something went wrong (${res.status})`, data)
  return data
}

export const api = {
  get: (p) => request('GET', p),
  post: (p, b) => request('POST', p, b ?? {}),
  put: (p, b) => request('PUT', p, b),
  del: (p) => request('DELETE', p),
}

export const enc = (s) => encodeURIComponent(s)
export const encPath = (p) => p.split('/').map(encodeURIComponent).join('/')

// upload sends one file with progress callbacks (fetch can't report upload
// progress). Resolves with the server's reply.
export function upload(file, onProgress) {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open('POST', '/api/library')
    xhr.upload.onprogress = (e) => e.lengthComputable && onProgress(e.loaded / e.total)
    xhr.onload = () => {
      let data = null
      try { data = JSON.parse(xhr.responseText) } catch {}
      if (xhr.status >= 200 && xhr.status < 300) resolve(data)
      else reject(new ApiError(xhr.status, data?.error || `Upload failed (${xhr.status})`, data))
    }
    xhr.onerror = () => reject(new ApiError(0, 'Upload failed: lost connection'))
    const fd = new FormData()
    fd.append('file', file)
    xhr.send(fd)
  })
}
