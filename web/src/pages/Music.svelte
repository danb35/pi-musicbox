<script>
  import { ask } from '../lib/ask.svelte.js'
  import { live } from '../lib/live.svelte.js'
  import { api, upload, encPath } from '../lib/api.js'
  import { fmtBytes, fmtSongTime } from '../lib/format.js'

  let lib = $state(null)
  let q = $state('')
  let error = $state('')
  let note = $state('')
  let queue = $state([]) // {name, progress, status: waiting|uploading|done|error, message}
  let dragOver = $state(false)
  let input

  const ACCEPT = 'audio/*,.mp3,.m4a,.aac,.mp4,.flac,.ogg,.oga,.opus,.wav'

  async function load() {
    try { lib = await api.get('/library') } catch (e) { error = e.message }
  }
  $effect(() => { live.changes; load() })

  const songs = $derived.by(() => {
    const all = lib?.songs ?? []
    const s = q.trim().toLowerCase()
    if (!s) return all
    return all.filter((x) => [x.file, x.title, x.artist, x.album].some((v) => v?.toLowerCase().includes(s)))
  })

  const title = (s) => s.title || s.file.split('/').pop().replace(/\.[^.]+$/, '')

  let running = false
  async function addFiles(files) {
    for (const f of files) queue.push({ name: f.name, file: f, progress: 0, status: 'waiting', message: '' })
    if (running) return
    running = true
    for (const item of queue) {
      if (item.status !== 'waiting') continue
      item.status = 'uploading'
      try {
        const res = await upload(item.file, (p) => (item.progress = p))
        item.status = 'done'
        item.message = res.file !== item.name ? `saved as ${res.file}` : ''
      } catch (e) {
        item.status = 'error'
        item.message = e.message
      }
      item.file = null
    }
    running = false
    load()
  }
  function onPick(e) { addFiles([...e.target.files]); e.target.value = '' }
  function onDrop(e) { e.preventDefault(); dragOver = false; addFiles([...e.dataTransfer.files]) }
  const clearDone = () => (queue = queue.filter((i) => i.status === 'uploading' || i.status === 'waiting'))

  async function remove(s) {
    if (!(await ask(`Delete “${title(s)}”? It will also be removed from any playlists.`, { ok: 'Delete', danger: true }))) return
    error = note = ''
    try {
      const res = await api.del('/library/' + encPath(s.file))
      if (res.removed_from_playlists.length) note = `“${title(s)}” was also removed from: ${res.removed_from_playlists.join(', ')}.`
      load()
    } catch (e) { error = e.message }
  }
</script>

<h1>Music</h1>
{#if error}<div class="banner error">{error}</div>{/if}
{#if note}<div class="banner">{note}</div>{/if}

<section
  class="card drop"
  class:over={dragOver}
  ondragover={(e) => { e.preventDefault(); dragOver = true }}
  ondragleave={() => (dragOver = false)}
  ondrop={onDrop}
  aria-label="Upload music"
>
  <button class="primary" onclick={() => input.click()}>＋ Add music</button>
  <p class="muted small">or drop files here · MP3, AAC/M4A, FLAC, OGG, Opus, WAV</p>
  <input bind:this={input} type="file" multiple accept={ACCEPT} onchange={onPick} hidden />
  {#if lib}<p class="muted small">{fmtBytes(lib.free_bytes)} free</p>{/if}

  {#if queue.length}
    <ul class="list uploads">
      {#each queue as item}
        <li>
          <div class="grow">
            <div class="ellipsis">{item.name}</div>
            {#if item.status === 'uploading' || item.status === 'waiting'}
              <progress max="1" value={item.progress}></progress>
            {:else if item.status === 'error'}
              <div class="small err">{item.message}</div>
            {:else}
              <div class="small muted">Added{item.message ? ` (${item.message})` : ''}</div>
            {/if}
          </div>
          <span class="small">{item.status === 'done' ? '✓' : item.status === 'error' ? '✕' : Math.round(item.progress * 100) + '%'}</span>
        </li>
      {/each}
    </ul>
    {#if queue.every((i) => i.status === 'done' || i.status === 'error')}
      <button class="small" onclick={clearDone}>Clear list</button>
    {/if}
  {/if}
</section>

<section class="card">
  <input type="search" placeholder="Search music" bind:value={q} class="search" aria-label="Search music" />
  {#if !lib}
    <p class="empty">Loading…</p>
  {:else if !songs.length}
    <p class="empty">{q ? 'No matches.' : 'No music yet. Add some above.'}</p>
  {:else}
    <p class="muted small">{songs.length} {songs.length === 1 ? 'song' : 'songs'}</p>
    <ul class="list">
      {#each songs as s (s.file)}
        <li>
          <div class="grow">
            <div class="ellipsis">{title(s)}</div>
            <div class="small muted ellipsis">{s.artist || s.file}{s.duration ? ' · ' + fmtSongTime(s.duration) : ''}</div>
          </div>
          <button class="small danger" onclick={() => remove(s)} aria-label={'Delete ' + title(s)}>Delete</button>
        </li>
      {/each}
    </ul>
  {/if}
</section>

<style>
  .drop { text-align: center; border-style: dashed; }
  .drop.over { border-color: var(--accent); background: var(--accent-soft); }
  .uploads { text-align: left; margin-top: 8px; }
  progress { width: 100%; accent-color: var(--accent); }
  .err { color: var(--danger); }
  .search { width: 100%; margin-bottom: 8px; }
</style>
