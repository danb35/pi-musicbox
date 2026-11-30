<script>
  import { ask } from '../lib/ask.svelte.js'
  import { live } from '../lib/live.svelte.js'
  import { api, enc } from '../lib/api.js'
  import { go } from '../lib/router.svelte.js'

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
  let dragFrom = $state(-1)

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
  function move(i, d) {
    const j = i + d
    if (j < 0 || j >= editing.songs.length) return
    const s = editing.songs
    ;[s[i], s[j]] = [s[j], s[i]]
  }
  function drop(i) {
    if (dragFrom < 0 || dragFrom === i) return
    const [x] = editing.songs.splice(dragFrom, 1)
    editing.songs.splice(i, 0, x)
    dragFrom = -1
  }

  async function save() {
    error = ''
    const name = editing.name.trim()
    if (!name) { error = 'Give the playlist a name.'; return }
    if (!editing.songs.length) { error = 'Add at least one song.'; return }
    saving = true
    try {
      if (editing.orig === null) await api.post('/playlists', { name, songs: editing.songs })
      else await api.put('/playlists/' + enc(editing.orig), { name, songs: editing.songs })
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

  <section class="card stack">
    <input type="text" placeholder="Playlist name" bind:value={editing.name} class="name" aria-label="Playlist name" />
    <h2>In this playlist ({editing.songs.length})</h2>
    {#if !editing.songs.length}
      <p class="muted">Tick songs below to add them.</p>
    {:else}
      <ol class="list order">
        {#each editing.songs as f, i (f + i)}
          <li draggable="true" ondragstart={() => (dragFrom = i)} ondragover={(e) => e.preventDefault()} ondrop={() => drop(i)}>
            <span class="muted num">{i + 1}</span>
            <span class="grow ellipsis">{label(f)}</span>
            <button class="small icon" onclick={() => move(i, -1)} disabled={i === 0} aria-label="Move up">↑</button>
            <button class="small icon" onclick={() => move(i, 1)} disabled={i === editing.songs.length - 1} aria-label="Move down">↓</button>
            <button class="small icon danger" onclick={() => editing.songs.splice(i, 1)} aria-label="Remove">✕</button>
          </li>
        {/each}
      </ol>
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
    <button class="primary grow" onclick={save} disabled={saving}>Save</button>
    {#if editing.orig !== null}<button class="danger" onclick={remove}>Delete</button>{/if}
  </div>
{/if}

<style>
  .head { margin-bottom: 8px; }
  .head h1 { margin: 0; }
  .item { color: inherit; text-decoration: none; }
  .name { width: 100%; }
  .order li { cursor: grab; }
  .num { width: 1.6em; text-align: right; }
  .actions { position: sticky; bottom: calc(70px + env(safe-area-inset-bottom)); }
</style>
