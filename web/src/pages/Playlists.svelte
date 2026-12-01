<script>
  import { ask } from '../lib/ask.svelte.js'
  import { live } from '../lib/live.svelte.js'
  import { api, enc, encPath } from '../lib/api.js'
  import { go } from '../lib/router.svelte.js'
  import { createUploader, hasFiles, ACCEPT } from '../lib/uploads.svelte.js'
  import UploadList from '../lib/UploadList.svelte'
  import SortableList from '../lib/SortableList.svelte'
  import SortHeading from '../lib/SortHeading.svelte'
  import { SvelteSet } from 'svelte/reactivity'
  import { screen, songTitle, sortSongs, nextSort, COLUMNS } from '../lib/songs.svelte.js'
  import { fmtSongTime } from '../lib/format.js'

  let { arg } = $props()

  let playlists = $state(null)
  let library = $state([])
  let error = $state('')

  $effect(() => {
    live.changes
    api.get('/playlists').then((p) => (playlists = p)).catch((e) => (error = e.message))
  })

  // --- editor ---
  let editing = $state(null) // {orig, name, songs}
  let filter = $state('')
  let saving = $state(false)
  let dropping = $state(false)
  let unsaved = $state(false)
  let picker = $state()

  // Files dropped or picked here are uploaded and appended to this playlist.
  // For an existing playlist each one is saved into it as soon as it's
  // uploaded, so nothing is lost if Save isn't pressed (issue #38); a new
  // playlist doesn't exist until it's named and saved.
  let appending = Promise.resolve()
  const uploader = createUploader((file) => {
    if (!editing) return
    if (!editing.songs.includes(file)) editing.songs.push(file)
    if (editing.orig === null) unsaved = true
    else {
      const name = editing.orig
      appending = appending
        .then(() => appendToPlaylist(name, file))
        .catch((e) => (error = `Uploaded ${file}, but couldn't add it to “${name}”: ${e.message}`))
    }
    api.get('/library').then((l) => (library = l.songs)).catch(() => {})
  })

  // Adds file to the end of the stored playlist, leaving any other unsaved
  // edits on this page for Save.
  async function appendToPlaylist(name, file) {
    const pl = (await api.get('/playlists')).find((x) => x.name === name)
    if (!pl) throw new Error('the playlist no longer exists')
    if (pl.songs.includes(file)) return
    await api.put('/playlists/' + enc(name), { name, songs: [...pl.songs, file] })
  }
  function onDrop(e) {
    if (!hasFiles(e)) return
    e.preventDefault()
    dropping = false
    uploader.add([...e.dataTransfer.files])
  }

  $effect(() => {
    if (!arg) { editing = null; return }
    error = ''
    api.get('/library').then((l) => (library = l.songs)).catch((e) => (error = e.message))
    if (arg === 'new') {
      editing = { orig: null, name: '', songs: [] }
    } else {
      api.get('/playlists').then((p) => {
        const pl = p.find((x) => x.name === arg)
        if (pl) editing = { orig: pl.name, name: pl.name, songs: [...pl.songs] }
        else error = `No playlist named “${arg}”.`
      })
    }
  })

  const byFile = $derived(new Map(library.map((s) => [s.file, s])))
  const meta = (file) => byFile.get(file) ?? { file }
  const label = (file) => songTitle(meta(file))
  const shown = $derived.by(() => {
    const f = filter.trim().toLowerCase()
    return f ? library.filter((s) => [s.file, s.title, s.artist, s.album].some((v) => v?.toLowerCase().includes(f))) : library
  })

  function toggle(file, on) {
    if (on) editing.songs.push(file)
    else editing.songs = editing.songs.filter((f) => f !== file)
    unsaved = true
  }

  // --- desktop: sorting and multi-select (lib/songs.svelte.js) ---
  // Sorting the playlist's own list reorders the playlist (Save keeps it);
  // its heading shows the sort only while the order still matches it.
  let psort = $state({ key: null, dir: 1 })
  const ordered = (key, dir) => sortSongs(editing.songs.map(meta), key, dir).map((s) => s.file)
  const pshown = $derived(
    psort.key && editing && ordered(psort.key, psort.dir).every((f, i) => f === editing.songs[i]) ? psort : { key: null, dir: 1 },
  )
  function sortPlaylist(key) {
    psort = nextSort(pshown, key)
    editing.songs = ordered(psort.key, psort.dir)
    unsaved = true
  }
  const psel = new SvelteSet()
  const pchosen = $derived(editing ? editing.songs.filter((f) => psel.has(f)) : [])
  const pall = $derived(!!editing?.songs.length && pchosen.length === editing.songs.length)
  let pbusy = $state(false)
  $effect(() => { arg; psel.clear() })

  function removeChosen() {
    editing.songs = editing.songs.filter((f) => !psel.has(f))
    psel.clear()
    unsaved = true
  }

  async function deleteChosen() {
    const list = pchosen
    const n = list.length
    if (!(await ask(`Delete ${n} ${n === 1 ? 'song' : 'songs'} from your music? ${n === 1 ? 'It' : 'They'} will be removed from every playlist, not just this one.`, { ok: 'Delete', danger: true }))) return
    pbusy = true
    error = ''
    const failed = []
    for (const f of list) {
      try {
        await api.del('/library/' + encPath(f))
        editing.songs = editing.songs.filter((x) => x !== f)
        psel.delete(f)
      } catch (e) { failed.push(`${label(f)} (${e.message})`) }
    }
    if (failed.length) error = `Couldn't delete ${failed.length}: ${failed.slice(0, 3).join('; ')}${failed.length > 3 ? '…' : ''}`
    pbusy = false
    api.get('/library').then((l) => (library = l.songs)).catch(() => {})
  }

  // The "Add songs" table sorts its view only.
  let asort = $state({ key: null, dir: 1 })
  const ashown = $derived(sortSongs(shown, asort.key, asort.dir))

  async function save() {
    error = ''
    const name = editing.name.trim()
    if (!name) { error = 'Give the playlist a name.'; return }
    if (!editing.songs.length) { error = 'Add at least one song.'; return }
    saving = true
    try {
      await appending // let uploads finish joining the playlist before a rename
      if (editing.orig === null) await api.post('/playlists', { name, songs: editing.songs })
      else await api.put('/playlists/' + enc(editing.orig), { name, songs: editing.songs })
      unsaved = false
      go('playlists')
    } catch (e) { error = e.message } finally { saving = false }
  }

  async function remove() {
    if (!(await ask(`Delete the playlist “${editing.orig}”? The songs stay in your music.`, { ok: 'Delete', danger: true }))) return
    error = ''
    try {
      await api.del('/playlists/' + enc(editing.orig))
      go('playlists')
    } catch (e) {
      error = e.status === 409 ? `Can't delete it: it's used by ${e.body.schedules.join(', ')}. Change those schedules first.` : e.message
    }
  }
</script>

{#if error}<div class="banner error">{error}</div>{/if}

{#if !arg}
  <div class="row head">
    <h1 class="grow">Playlists</h1>
    <a class="button primary" href="#/playlists/new">＋ New</a>
  </div>
  <section class="card">
    {#if !playlists}
      <p class="empty">Loading…</p>
    {:else if !playlists.length}
      <p class="empty">No playlists yet.</p>
    {:else}
      <ul class="list">
        {#each playlists as p (p.name)}
          <li>
            <a class="grow item" href={'#/playlists/' + enc(p.name)}>
              <div class="ellipsis">{p.name}</div>
              <div class="small muted">{p.songs.length} {p.songs.length === 1 ? 'song' : 'songs'}</div>
            </a>
            <span class="muted">›</span>
          </li>
        {/each}
      </ul>
    {/if}
  </section>
{:else if editing}
  <div class="row head">
    <a href="#/playlists" class="button small">‹ Back</a>
    <h1 class="grow">{editing.orig === null ? 'New playlist' : 'Edit playlist'}</h1>
  </div>

  <section
    class="card stack"
    role="group"
    aria-label="Songs in this playlist; drop music files here to add them"
    class:over={dropping}
    ondragover={(e) => { if (hasFiles(e)) { e.preventDefault(); dropping = true } }}
    ondragleave={(e) => { if (!e.currentTarget.contains(e.relatedTarget)) dropping = false }}
    ondrop={onDrop}
  >
    <input type="text" placeholder="Playlist name" bind:value={editing.name} class="name" aria-label="Playlist name" />
    <h2>In this playlist ({editing.songs.length})</h2>
    {#if !editing.songs.length}
      <p class="muted">Tick songs below, or drop music files here.</p>
    {:else}
      {#if screen.wide}
        {#if pchosen.length}
          <div class="batch row">
            <span class="grow"><b>{pchosen.length}</b> selected</span>
            <button class="small" onclick={removeChosen} disabled={pbusy}>Remove from playlist</button>
            <button class="small danger" onclick={deleteChosen} disabled={pbusy}>{pbusy ? 'Deleting…' : 'Delete from music'}</button>
            <button class="small" onclick={() => psel.clear()} disabled={pbusy}>Clear</button>
          </div>
        {/if}
        <div class="plhead">
          <span class="handlespace"></span>
          <div class="songrow plrow songhead grow">
            <input type="checkbox" checked={pall} indeterminate={pchosen.length > 0 && !pall}
              onchange={(e) => { psel.clear(); if (e.target.checked) editing.songs.forEach((f) => psel.add(f)) }}
              aria-label="Select all songs in this playlist" />
            <span class="muted num">#</span>
            {#each COLUMNS as col}<SortHeading {col} sort={pshown} onsort={sortPlaylist} />{/each}
            <span></span>
          </div>
        </div>
      {/if}
      <SortableList bind:items={editing.songs} label="song">
        {#snippet row(f, i)}
          {#if screen.wide}
            <div class="songrow plrow grow" class:chosen={psel.has(f)}>
              <input type="checkbox" checked={psel.has(f)} onchange={(e) => (e.target.checked ? psel.add(f) : psel.delete(f))} aria-label={`Select ${label(f)}`} />
              <span class="muted num">{i + 1}</span>
              <span class="ellipsis" title={f}>{label(f)}</span>
              <span class="ellipsis muted">{meta(f).artist ?? ''}</span>
              <span class="ellipsis muted">{meta(f).album ?? ''}</span>
              <span class="muted num">{fmtSongTime(meta(f).duration)}</span>
              <button class="small icon danger" onclick={() => { psel.delete(f); editing.songs.splice(i, 1); unsaved = true }} aria-label={`Remove ${label(f)}`}>✕</button>
            </div>
          {:else}
            <span class="muted num">{i + 1}</span>
            <span class="grow ellipsis">{label(f)}</span>
            <button class="small icon danger" onclick={() => { editing.songs.splice(i, 1); unsaved = true }} aria-label={`Remove ${label(f)}`}>✕</button>
          {/if}
        {/snippet}
      </SortableList>
    {/if}
    <div class="row">
      <button class="small" onclick={() => picker.click()}>＋ Upload into this playlist</button>
      <span class="muted small">or drop files here{editing.orig === null ? '' : '; they’re added as they upload'}</span>
      <input bind:this={picker} type="file" multiple accept={ACCEPT} hidden onchange={(e) => { uploader.add([...e.target.files]); e.target.value = '' }} />
    </div>
    <UploadList {uploader} />
    {#if unsaved && editing.orig !== null && !uploader.busy}
      <p class="muted small">Press Save to keep the changes to this playlist.</p>
    {/if}
  </section>

  <section class="card">
    <h2>Add songs</h2>
    <input type="search" placeholder="Search music" bind:value={filter} class="name" aria-label="Search music" />
    {#if !library.length}
      <p class="empty">No music yet. <a href="#/music">Add some</a>.</p>
    {:else if screen.wide}
      <div class="songrow songhead" role="row">
        <span class="muted small">Add</span>
        {#each COLUMNS as col}<SortHeading {col} sort={asort} onsort={(k) => (asort = nextSort(asort, k))} />{/each}
        <span></span>
      </div>
      <ul class="list">
        {#each ashown as s (s.file)}
          <li class="songrow">
            <input type="checkbox" checked={editing.songs.includes(s.file)} onchange={(e) => toggle(s.file, e.target.checked)} aria-label={'In this playlist: ' + songTitle(s)} />
            <span class="ellipsis" title={s.file}>{songTitle(s)}</span>
            <span class="ellipsis muted">{s.artist || ''}</span>
            <span class="ellipsis muted">{s.album || ''}</span>
            <span class="muted num">{fmtSongTime(s.duration)}</span>
            <span></span>
          </li>
        {/each}
      </ul>
    {:else}
      <ul class="list">
        {#each shown as s (s.file)}
          <li>
            <label class="check grow">
              <input type="checkbox" checked={editing.songs.includes(s.file)} onchange={(e) => toggle(s.file, e.target.checked)} />
              <span class="ellipsis">{s.title || s.file}</span>
            </label>
          </li>
        {/each}
      </ul>
    {/if}
  </section>

  <div class="row actions">
    <button class="primary grow" onclick={save} disabled={saving || uploader.busy}>{uploader.busy ? 'Uploading…' : 'Save'}</button>
    {#if editing.orig !== null}<button class="danger" onclick={remove}>Delete</button>{/if}
  </div>
{:else if !error}
  <p class="empty">Loading…</p>
{/if}

<style>
  .head { margin-bottom: 8px; }
  .head h1 { margin: 0; }
  .item { color: inherit; text-decoration: none; }
  .name { width: 100%; }
  .over { border-color: var(--accent); background: var(--accent-soft); }
  .num { width: 1.6em; text-align: right; }
  .songrow .num { width: auto; }
  .plrow { --cols: 28px 2.2em minmax(0, 2.2fr) minmax(0, 1.4fr) minmax(0, 1.4fr) 3.6em auto; }
  .plhead { display: flex; gap: 10px; align-items: center; }
  .handlespace { width: 40px; flex: none; }
  .actions { position: sticky; bottom: calc(70px + env(safe-area-inset-bottom)); }
</style>
