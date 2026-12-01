<script>
  import { ask } from '../lib/ask.svelte.js'
  import { live } from '../lib/live.svelte.js'
  import { api, encPath } from '../lib/api.js'
  import { createUploader, ACCEPT } from '../lib/uploads.svelte.js'
  import UploadList from '../lib/UploadList.svelte'
  import { fmtBytes, fmtSongTime } from '../lib/format.js'
  import { SvelteSet } from 'svelte/reactivity'
  import { screen, songTitle, sortSongs, nextSort, COLUMNS } from '../lib/songs.svelte.js'
  import SortHeading from '../lib/SortHeading.svelte'

  let lib = $state(null)
  let q = $state('')
  let error = $state('')
  let note = $state('')
  let dragOver = $state(false)
  let input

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

  const title = songTitle

  // Desktop table: sorting and multi-select. The selection only ever acts
  // on songs the search currently shows.
  let sort = $state({ key: null, dir: 1 })
  const sorted = $derived(sortSongs(songs, sort.key, sort.dir))
  const sel = new SvelteSet()
  const chosen = $derived(sorted.filter((s) => sel.has(s.file)))
  const allChosen = $derived(sorted.length > 0 && chosen.length === sorted.length)
  let busy = $state(false)

  function chooseAll(on) {
    sel.clear()
    if (on) for (const s of sorted) sel.add(s.file)
  }

  async function removeChosen() {
    const list = chosen
    const n = list.length
    if (!(await ask(`Delete ${n} ${n === 1 ? 'song' : 'songs'}? ${n === 1 ? 'It' : 'They'} will also be removed from any playlists.`, { ok: 'Delete', danger: true }))) return
    busy = true
    error = note = ''
    const from = new Set()
    const failed = []
    for (const s of list) {
      try {
        const res = await api.del('/library/' + encPath(s.file))
        res.removed_from_playlists.forEach((p) => from.add(p))
        sel.delete(s.file)
      } catch (e) { failed.push(`${title(s)} (${e.message})`) }
    }
    const done = n - failed.length
    note = `Deleted ${done} ${done === 1 ? 'song' : 'songs'}.` + (from.size ? ` Also removed from: ${[...from].join(', ')}.` : '')
    if (failed.length) error = `Couldn't delete ${failed.length}: ${failed.slice(0, 3).join('; ')}${failed.length > 3 ? '…' : ''}`
    busy = false
    load()
  }

  const uploader = createUploader(() => load())
  function onPick(e) { uploader.add([...e.target.files]); e.target.value = '' }
  function onDrop(e) { e.preventDefault(); dragOver = false; uploader.add([...e.dataTransfer.files]) }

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

  <UploadList {uploader} />
</section>

<section class="card">
  <input type="search" placeholder="Search music" bind:value={q} class="search" aria-label="Search music" />
  {#if !lib}
    <p class="empty">Loading…</p>
  {:else if !songs.length}
    <p class="empty">{q ? 'No matches.' : 'No music yet. Add some above.'}</p>
  {:else}
    <p class="muted small">{songs.length} {songs.length === 1 ? 'song' : 'songs'}</p>
    {#if screen.wide}
      {#if chosen.length}
        <div class="batch row">
          <span class="grow"><b>{chosen.length}</b> selected</span>
          <button class="small danger" onclick={removeChosen} disabled={busy}>{busy ? 'Deleting…' : 'Delete selected'}</button>
          <button class="small" onclick={() => sel.clear()} disabled={busy}>Clear</button>
        </div>
      {/if}
      <div class="songrow songhead" role="row">
        <input type="checkbox" checked={allChosen} indeterminate={chosen.length > 0 && !allChosen}
          onchange={(e) => chooseAll(e.target.checked)} aria-label="Select all shown songs" />
        {#each COLUMNS as col}<SortHeading {col} {sort} onsort={(k) => (sort = nextSort(sort, k))} />{/each}
        <span></span>
      </div>
      <ul class="list">
        {#each sorted as s (s.file)}
          <li class="songrow" class:chosen={sel.has(s.file)}>
            <input type="checkbox" checked={sel.has(s.file)} onchange={(e) => (e.target.checked ? sel.add(s.file) : sel.delete(s.file))} aria-label={'Select ' + title(s)} />
            <span class="ellipsis" title={s.file}>{title(s)}</span>
            <span class="ellipsis muted">{s.artist || ''}</span>
            <span class="ellipsis muted">{s.album || ''}</span>
            <span class="muted num">{fmtSongTime(s.duration)}</span>
            <button class="small danger" onclick={() => remove(s)} aria-label={'Delete ' + title(s)}>Delete</button>
          </li>
        {/each}
      </ul>
    {:else}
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
  {/if}
</section>

<style>
  .drop { text-align: center; border-style: dashed; }
  .drop.over { border-color: var(--accent); background: var(--accent-soft); }
  .search { width: 100%; margin-bottom: 8px; }
</style>
