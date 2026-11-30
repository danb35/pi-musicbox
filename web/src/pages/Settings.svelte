<script>
  import { api } from '../lib/api.js'
  import { fmtTime } from '../lib/format.js'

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
  <section class="card stack">
    <h2>Location and time</h2>
    <p class="muted small">Needed for sunrise and sunset schedules. Find your coordinates on any map app (long-press a spot).</p>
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
{:else if !error}
  <p class="empty">Loading…</p>
{/if}

<style>
  .wide { width: 100%; }
  label input[type="text"] { width: 100%; }
</style>
