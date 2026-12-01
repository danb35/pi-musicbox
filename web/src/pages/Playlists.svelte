<script>
  import { ask } from '../lib/ask.svelte.js'
  import { live } from '../lib/live.svelte.js'
  import { api, enc } from '../lib/api.js'
  import { go } from '../lib/router.svelte.js'
  import { createUploader, hasFiles, ACCEPT } from '../lib/uploads.svelte.js'
  import UploadList from '../lib/UploadList.svelte'
  import SortableList from '../lib/SortableList.svelte'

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

  const label = (file) => {
    const s = library.find((x) => x.file === file)
    return s?.title || file.split('/').pop().replace(/\.[^.]+$/, '')
  }
  const shown = $derived.by(() => {
    const f = filter.trim().toLowerCase()
    return f ? library.filter((s) => [s.file, s.title, s.artist].some((v) => v?.toLowerCase().includes(f))) : library
  })

  function toggle(file, on) {
    if (on) editing.songs.push(file)
    else editing.songs = editing.songs.filter((f) => f !== file)
  }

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
      <SortableList bind:items={editing.songs} label="song">
        {#snippet row(f, i)}
          <span class="muted num">{i + 1}</span>
          <span class="grow ellipsis">{label(f)}</span>
          <button class="small icon danger" onclick={() => { editing.songs.splice(i, 1); unsaved = true }} aria-label={`Remove ${label(f)}`}>✕</button>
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
{/if}

<style>
  .head { margin-bottom: 8px; }
  .head h1 { margin: 0; }
  .item { color: inherit; text-decoration: none; }
  .name { width: 100%; }
  .over { border-color: var(--accent); background: var(--accent-soft); }
  .num { width: 1.6em; text-align: right; }
  .actions { position: sticky; bottom: calc(70px + env(safe-area-inset-bottom)); }
</style>
