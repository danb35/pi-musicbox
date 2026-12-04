<script>
  import { ask } from '../lib/ask.svelte.js'
  import { api } from '../lib/api.js'
  import { fmtTime } from '../lib/format.js'
  import WifiSettings from './WifiSettings.svelte'
  import SpeakerSettings from './SpeakerSettings.svelte'
  import PinSettings from './PinSettings.svelte'
  import ReadOnlySettings from './ReadOnlySettings.svelte'
  import PowerSettings from './PowerSettings.svelte'

  let sys = $state(null)
  let form = $state(null)
  let error = $state('')
  let saved = $state(false)
  let saving = $state(false)

  const zones = (() => { try { return Intl.supportedValuesOf('timeZone') } catch { return [] } })()
  const phoneZone = Intl.DateTimeFormat().resolvedOptions().timeZone

  async function load() {
    try {
      sys = await api.get('/system')
      const s = sys.settings
      form = {
        hasLocation: !!s.location,
        lat: s.location?.lat ?? '',
        lon: s.location?.lon ?? '',
        timezone: s.location?.timezone ?? sys.timezone ?? phoneZone,
        quiet: !!s.quiet_hours,
        quietFrom: s.quiet_hours?.from ?? '22:00',
        quietTo: s.quiet_hours?.to ?? '07:00',
        capVolume: !!s.max_volume,
        maxVolume: s.max_volume || 80,
      }
    } catch (e) { error = e.message }
  }
  load()

  let hostname = $state('')
  let renaming = $state(false)
  $effect(() => { if (sys && !hostname) hostname = sys.hostname || '' })

  async function rename() {
    error = ''
    const name = hostname.trim().toLowerCase()
    if (!/^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(name)) {
      error = 'Use lowercase letters, digits and hyphens (no spaces), e.g. front-yard.'
      return
    }
    if (name === sys.hostname) return
    if (!(await ask(`Rename the music box to “${name}”? It will be at http://${name}.local from now on.`, { ok: 'Rename' }))) return
    renaming = true
    try {
      await api.put('/system/hostname', { hostname: name })
      if (location.hostname.endsWith('.local')) {
        location.href = `http://${name}.local/#/settings`
      } else {
        sys.hostname = name
        saved = true
      }
    } catch (e) { error = e.message } finally { renaming = false }
  }

  // Town search fills in coordinates and time zone (§6.5).
  let townQ = $state('')
  let towns = $state([])
  let townCredit = $state('')
  let townTimer
  function searchTowns() {
    clearTimeout(townTimer)
    const q = townQ.trim()
    if (q.length < 2) { towns = []; return }
    townTimer = setTimeout(async () => {
      try {
        const r = await api.get('/system/cities?q=' + encodeURIComponent(q))
        towns = r.results
        townCredit = r.attribution
      } catch {}
    }, 250)
  }
  function pickTown(t) {
    form.lat = t.lat
    form.lon = t.lon
    if (zones.includes(t.timezone) || !zones.length) form.timezone = t.timezone
    townQ = t.label
    towns = []
    saved = false
  }

  async function save() {
    error = ''
    saved = false
    const body = {}
    if (form.lat !== '' || form.lon !== '') {
      const lat = Number(form.lat), lon = Number(form.lon)
      if (!Number.isFinite(lat) || !Number.isFinite(lon) || form.lat === '' || form.lon === '') {
        error = 'Enter both latitude and longitude as numbers, e.g. 40.71 and -74.01.'
        return
      }
      body.location = { lat, lon, timezone: form.timezone }
    }
    if (form.quiet) body.quiet_hours = { from: form.quietFrom, to: form.quietTo }
    if (form.capVolume) body.max_volume = Number(form.maxVolume)
    saving = true
    try {
      sys = await api.put('/system', body)
      saved = true
    } catch (e) { error = e.message } finally { saving = false }
  }
</script>

<h1>Settings</h1>
{#if error}<div class="banner error">{error}</div>{/if}
{#if saved}<div class="banner">Saved.</div>{/if}

{#if form}
  <SpeakerSettings />

  <WifiSettings />

  <a class="card linkcard row" href="#/power">
    <span class="grow"><strong>Battery</strong><br /><span class="muted small">Charge, history and low-battery settings</span></span>
    <span class="muted">›</span>
  </a>

  <section class="card stack">
    <h2>Device name</h2>
    <p class="muted small">The music box is at <strong>http://{sys.hostname}.local</strong> on your Wi-Fi.</p>
    <div class="row">
      <input type="text" bind:value={hostname} class="grow" autocapitalize="off" aria-label="Device name" />
      <button onclick={rename} disabled={renaming}>Rename</button>
    </div>
  </section>

  <section class="card stack">
    <h2>Location and time</h2>
    <p class="muted small">Needed for sunrise and sunset schedules.</p>
    <div class="town">
      <input type="search" placeholder="Find your town, e.g. Springfield, IL" bind:value={townQ} oninput={searchTowns} class="wide" aria-label="Find your town" autocomplete="off" />
      {#if towns.length}
        <ul class="list towns">
          {#each towns as t}
            <li><button class="pick grow" onclick={() => pickTown(t)}>{t.label}<span class="muted small"> · {t.timezone.replaceAll('_', ' ')}</span></button></li>
          {/each}
        </ul>
        <p class="muted small">{townCredit}</p>
      {/if}
    </div>
    <p class="muted small">Or enter coordinates (long-press a spot in any map app):</p>
    <div class="row">
      <label class="grow">Latitude<br /><input type="text" inputmode="decimal" placeholder="40.71" bind:value={form.lat} /></label>
      <label class="grow">Longitude<br /><input type="text" inputmode="decimal" placeholder="-74.01" bind:value={form.lon} /></label>
    </div>
    <label>Time zone<br />
      <select bind:value={form.timezone} class="wide">
        {#each zones.length ? zones : [form.timezone] as z}<option value={z}>{z.replaceAll('_', ' ')}</option>{/each}
      </select>
    </label>
    {#if form.timezone !== phoneZone}
      <button class="link small" onclick={() => (form.timezone = phoneZone)}>Use this phone's time zone ({phoneZone})</button>
    {/if}
    <p class="muted small">Music box time: {fmtTime(sys.time, sys.timezone)} ({sys.timezone})</p>
  </section>

  <section class="card stack">
    <h2>Quiet hours</h2>
    <label class="check"><input type="checkbox" bind:checked={form.quiet} /> Never play schedules during quiet hours</label>
    {#if form.quiet}
      <div class="row">
        <label>From<br /><input type="time" bind:value={form.quietFrom} /></label>
        <label>Until<br /><input type="time" bind:value={form.quietTo} /></label>
      </div>
      <p class="muted small">Pressing Play yourself still works.</p>
    {/if}
  </section>

  <section class="card stack">
    <h2>Volume limit</h2>
    <label class="check"><input type="checkbox" bind:checked={form.capVolume} /> Never go louder than</label>
    {#if form.capVolume}
      <label><span class="muted small">{form.maxVolume}%</span>
        <input type="range" min="10" max="100" bind:value={form.maxVolume} /></label>
    {/if}
  </section>

  <button class="primary wide" onclick={save} disabled={saving}>Save settings</button>

  <PinSettings />

  <ReadOnlySettings />

  <PowerSettings />
{:else if !error}
  <p class="empty">Loading…</p>
{/if}

<style>
  .wide { width: 100%; }
  .towns { margin-top: 4px; }
  .pick { justify-content: flex-start; text-align: left; background: none; border: none; padding: 0; font-weight: 500; min-height: var(--tap); }
  .linkcard { color: inherit; text-decoration: none; display: flex; }
  label input[type="text"] { width: 100%; }
</style>
