<script>
  import { live } from '../lib/live.svelte.js'
  import { api } from '../lib/api.js'
  import { fmtTime, fmtDay } from '../lib/format.js'
  import JoinNetwork from './JoinNetwork.svelte'
  import { auth } from '../lib/auth.svelte.js'

  let playlists = $state([])
  let choice = $state(localStorage.getItem('musicbox.playlist') || '')
  let shuffle = $state(localStorage.getItem('musicbox.shuffle') === '1')
  let error = $state('')
  let busy = $state(false)
  let joinNotice = $state('')

  const st = $derived(live.status)
  const tz = $derived(st?.timezone)
  const player = $derived(st?.player)
  const isPlaying = $derived(player?.state === 'play')

  $effect(() => {
    live.changes // refetch when anything changes (e.g. a playlist was added)
    api.get('/playlists').then((p) => {
      playlists = p
      if (!p.some((x) => x.name === choice)) choice = p[0]?.name || ''
    }).catch(() => {})
  })

  // Volume: follow the device unless the slider is being dragged.
  let dragging = $state(false)
  let localVol = $state(0)
  const volume = $derived(dragging ? localVol : (player?.volume ?? 0))
  let volTimer
  function onVolume(e) {
    dragging = true
    localVol = +e.target.value
    clearTimeout(volTimer)
    volTimer = setTimeout(send, 150)
  }
  async function send() {
    try { await api.post('/volume', { level: localVol }) } catch (e) { error = e.message }
  }
  function endDrag() { setTimeout(() => (dragging = false), 400) }

  async function act(fn) {
    error = ''
    busy = true
    try { await fn() } catch (e) { error = e.message } finally { busy = false }
  }
  const play = () => act(async () => {
    localStorage.setItem('musicbox.playlist', choice)
    localStorage.setItem('musicbox.shuffle', shuffle ? '1' : '0')
    await api.post('/play', { playlist: choice, shuffle })
  })
  const stop = () => act(() => api.post('/stop'))
  const resume = () => act(() => api.post('/resume'))
  const next = () => act(() => api.post('/next'))

  const until = (iso) => `${fmtDay(iso, tz) === 'today' ? '' : fmtDay(iso, tz) + ' at '}${fmtTime(iso, tz)}`

  const headline = $derived.by(() => {
    if (!st) return ''
    switch (st.reason) {
      case 'manual':
        return (st.playing ? 'Playing manually' : 'Stopped manually') +
          (st.manual_until ? ` — the schedule takes over again ${until(st.manual_until)}.` : '.')
      case 'schedule':
        return `Playing “${st.window.name}”` + (st.window.open_ended ? ' to the end of the playlist.' : ` until ${fmtTime(st.window.stop, tz)}.`)
      case 'quiet_hours':
        return `Quiet hours: “${st.window.name}” is paused.`
      case 'battery':
        return `Battery low: “${st.window.name}” is paused${st.battery_reason ? ` (${st.battery_reason})` : ''}.`
      default:
        return isPlaying ? 'Playing (started from another app).' : 'Nothing scheduled right now.'
    }
  })

  const song = $derived(player?.song)
  const songTitle = $derived(song ? (song.title || song.file.split('/').pop().replace(/\.[^.]+$/, '')) : '')
</script>

{#if error}<div class="banner error">{error}</div>{/if}
{#if st?.amp_fault}<div class="banner error">The amplifier has shut itself down (overheating, overload or a short). Check the speakers and wiring; it recovers by itself once the fault clears.</div>{/if}
{#if st?.player_error}<div class="banner error">The music player isn't responding. Shows can't play until it's back.</div>{/if}
{#if st && !st.location_set}
  <div class="banner">Location isn't set, so sunrise and sunset schedules can't run. <a href="#/settings">Set it in Settings</a>.</div>
{/if}
{#if st?.battery && st.battery.level !== 'normal'}
  <div class="banner">{st.battery.level === 'conserve' ? 'Saving battery: scheduled shows are quieter and shorter' : 'Battery low: scheduled shows are paused'}{st.battery_reason ? ` (${st.battery_reason})` : ''}. <a href="#/power">Battery</a></div>
{/if}
{#each st?.battery?.warnings ?? [] as w}<div class="banner">{w}</div>{/each}
{#each st?.warnings ?? [] as w}
  <div class="banner">Schedule problem: {w.message}</div>
{/each}

{#if !st}
  <p class="empty">Connecting to the music box…</p>
{:else}
  {#if st.wifi?.mode === 'hotspot' || joinNotice}
    <!-- The captive portal lands here: offer Wi-Fi setup first. -->
    <section class="card setup">
      <h2>Connect the music box to Wi-Fi</h2>
      {#if joinNotice}
        <p>{joinNotice}</p>
      {:else}
        <p class="muted small">It's running its own setup hotspot because it can't reach a saved network. Pick your Wi-Fi:</p>
        <JoinNetwork autoScan onJoined={(ssid, host) => (joinNotice = `Joining “${ssid}”. Reconnect this phone to “${ssid}”, then open http://${host}.local`)} />
      {/if}
    </section>
  {/if}
  <section class="card now">
    <p class="headline">{headline}</p>
    {#if song}
      <p class="song ellipsis">♪ {songTitle}{#if song.artist}<span class="muted"> — {song.artist}</span>{/if}</p>
    {/if}

    {#if isPlaying}
      <div class="row controls">
        <button class="big primary grow" onclick={stop} disabled={busy}>■ Stop</button>
        <button class="big skip" onclick={next} disabled={busy} aria-label="Next track" title="Next track">⏭ Next</button>
      </div>
    {:else if playlists.length}
      <div class="row picker">
        <select bind:value={choice} class="grow" aria-label="Playlist">
          {#each playlists as p}<option value={p.name}>{p.name}</option>{/each}
        </select>
        <label class="check"><input type="checkbox" bind:checked={shuffle} /> Shuffle</label>
      </div>
      <button class="big primary" onclick={play} disabled={busy || !choice}>▶ Play</button>
    {:else}
      <p class="muted">No playlists yet. <a href="#/music">Add music</a>, then <a href="#/playlists">make a playlist</a>.</p>
    {/if}

    {#if st.reason === 'manual'}
      <button class="resume" onclick={resume} disabled={busy}>Resume schedule</button>
    {/if}

    <label class="vol">
      <span class="muted small">Volume {volume}%</span>
      <input type="range" min="0" max="100" value={volume} oninput={onVolume} onchange={endDrag} disabled={!player} />
    </label>
  </section>

  {#if st.next_show}
    {@const n = st.next_show}
    <section class="card">
      <h2>Next show</h2>
      <p><strong>{n.name}</strong> starts {fmtDay(n.start, tz)} at {fmtTime(n.start, tz)}
        {#if n.open_ended}and plays to the end of the playlist{:else}and plays until {fmtTime(n.stop, tz)}{#if n.stop_at_playlist_end} (or until the playlist ends){/if}{/if}.</p>
      <a href="#/schedules" class="small">All schedules</a>
    </section>
  {:else}
    <section class="card">
      <h2>Next show</h2>
      <p class="muted">Nothing scheduled in the next week. <a href="#/schedules">Add a schedule</a>.</p>
    </section>
  {/if}

  <div class="row chips">
    <span class="chip">🕓 {fmtTime(st.time, tz)} <span class="muted">{tz}</span></span>
    {#if auth.pinSet && !auth.authorized}
      <button class="chip lock" onclick={() => (auth.needed = true)}>🔒 Locked · Unlock</button>
    {/if}
    {#if st.battery?.missing}
      <a class="chip warn" href="#/power">🔋 No sensor</a>
    {:else if st.battery}
      {@const b = st.battery}
      <a class="chip" class:warn={b.level !== 'normal'} href="#/power">🔋 {b.percent != null ? b.percent + '%' : b.volts.toFixed(1) + ' V'}{b.charging ? ' ⚡' : ''}</a>
    {/if}
    {#if st.wifi}
      {#if st.wifi.mode === 'client'}
        <span class="chip">📶 {st.wifi.ssid}</span>
      {:else if st.wifi.mode === 'hotspot'}
        <span class="chip warn">📡 Hotspot {st.wifi.ssid}</span>
      {:else}
        <span class="chip warn">📶 Not connected</span>
      {/if}
    {/if}
  </div>
{/if}

<style>
  .headline { font-size: 1.15rem; font-weight: 600; }
  .song { margin-top: -4px; }
  .big { width: 100%; min-height: 64px; font-size: 1.25rem; margin: 8px 0; }
  .controls { flex-wrap: nowrap; }
  .controls .skip { width: auto; flex: 0 0 auto; padding: 0 20px; }
  .picker { margin-top: 8px; }
  .resume { width: 100%; }
  .vol { display: block; margin-top: 12px; }
  .chips { margin-top: 4px; }
  .setup { border-color: var(--accent); }
  .lock { border: none; cursor: pointer; font: inherit; font-size: 0.85rem; min-height: 0; }
</style>
