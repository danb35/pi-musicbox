<script>
  import { ask } from '../lib/ask.svelte.js'
  import { live } from '../lib/live.svelte.js'
  import { api } from '../lib/api.js'
  import { go } from '../lib/router.svelte.js'
  import { DAYS, fmtTime, fmtDate } from '../lib/format.js'
  import { blankForm, toSchedule, fromSchedule } from '../lib/scheduleForm.js'

  let { arg } = $props()

  let form = $state(null)
  let playlists = $state([])
  let outputs = $state([])
  let error = $state('')
  let saving = $state(false)
  let preview = $state(null)
  let previewError = $state('')

  const tz = $derived(live.status?.timezone)
  const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
  const DAY_LABEL = { mon: 'Mon', tue: 'Tue', wed: 'Wed', thu: 'Thu', fri: 'Fri', sat: 'Sat', sun: 'Sun' }
  const WHEN = [
    ['time', 'at a set time'], ['sunset', 'at sunset'], ['civil_dusk', 'at dusk'],
    ['sunrise', 'at sunrise'], ['civil_dawn', 'at dawn'],
  ]

  $effect(() => {
    error = ''
    api.get('/outputs').then((o) => (outputs = o.outputs)).catch(() => {})
    api.get('/playlists').then((p) => {
      playlists = p
      if (arg === 'new') form = blankForm(p[0]?.name ?? '')
    }).catch((e) => (error = e.message))
    if (arg !== 'new') {
      api.get('/schedules/' + arg).then((sc) => (form = fromSchedule(sc))).catch((e) => (error = e.message))
    }
  })

  // Live preview of the unsaved schedule (debounced).
  let timer
  $effect(() => {
    if (!form) return
    const body = { schedule: toSchedule(form), days: 7 }
    clearTimeout(timer)
    timer = setTimeout(async () => {
      try {
        preview = await api.post('/schedules/preview', body)
        previewError = ''
      } catch (e) {
        previewError = e.message
      }
    }, 300)
  })

  const location = $derived(live.status?.location_set)
  const solar = $derived(form && (form.startMode !== 'time' || !['time', 'duration', 'end_of_playlist'].includes(form.stopMode)))

  function toggleDay(d) {
    form.days = form.days.includes(d) ? form.days.filter((x) => x !== d) : DAYS.filter((x) => x === d || form.days.includes(x))
  }

  async function save() {
    error = ''
    if (!form.playlist) { error = 'Pick a playlist to play.'; return }
    if (form.daysMode === 'custom' && !form.days.length) { error = 'Pick at least one day.'; return }
    saving = true
    try {
      const sc = toSchedule(form)
      if (form.id) await api.put('/schedules/' + form.id, sc)
      else await api.post('/schedules', sc)
      go('schedules')
    } catch (e) { error = e.message } finally { saving = false }
  }

  async function remove() {
    if (!(await ask(`Delete the schedule “${form.name}”?`, { ok: 'Delete', danger: true }))) return
    try { await api.del('/schedules/' + form.id); go('schedules') } catch (e) { error = e.message }
  }
</script>

<div class="row head">
  <a href="#/schedules" class="button small">‹ Back</a>
  <h1 class="grow">{arg === 'new' ? 'New schedule' : 'Edit schedule'}</h1>
</div>
{#if error}<div class="banner error">{error}</div>{/if}

{#if form}
  {#if solar && !location}
    <div class="banner">Sunrise and sunset times need the music box's location. <a href="#/settings">Set it in Settings</a>.</div>
  {/if}

  <section class="card stack">
    <input type="text" placeholder="Name, e.g. Holiday evening" bind:value={form.name} class="wide" aria-label="Schedule name" />

    <div class="sentence">
      <span class="lead">Start</span>
      {#if form.startMode !== 'time'}
        <input type="number" min="0" max="600" bind:value={form.startOff} aria-label="Minutes" /> <span>min</span>
        <select bind:value={form.startDir} aria-label="Before or after"><option value="before">before</option><option value="after">after</option></select>
      {/if}
      <select bind:value={form.startMode} aria-label="Start">
        {#each WHEN as [v, l]}<option value={v}>{form.startMode !== 'time' && v !== 'time' ? l.replace(/^at /, '') : l}</option>{/each}
      </select>
      {#if form.startMode === 'time'}<input type="time" bind:value={form.startAt} aria-label="Start time" />{/if}
    </div>

    <div class="sentence">
      <span class="lead">Stop</span>
      <select bind:value={form.stopMode} aria-label="Stop">
        <option value="duration">after</option>
        <option value="time">at a set time</option>
        <option value="end_of_playlist">at the end of the playlist</option>
        <option value="sunrise">at sunrise</option>
        <option value="civil_dawn">at dawn</option>
        <option value="sunset">at sunset</option>
        <option value="civil_dusk">at dusk</option>
      </select>
      {#if form.stopMode === 'duration'}
        <input type="number" min="0" max="24" bind:value={form.durH} aria-label="Hours" /> <span>hr</span>
        <input type="number" min="0" max="59" step="5" bind:value={form.durM} aria-label="Minutes" /> <span>min</span>
      {:else if form.stopMode === 'time'}
        <input type="time" bind:value={form.stopAt} aria-label="Stop time" />
      {:else if form.stopMode !== 'end_of_playlist'}
        <input type="number" min="0" max="600" bind:value={form.stopOff} aria-label="Minutes" /> <span>min</span>
        <select bind:value={form.stopDir} aria-label="Before or after"><option value="before">before</option><option value="after">after</option></select>
      {/if}
    </div>

    <div class="sentence">
      <span class="lead">On</span>
      <select bind:value={form.daysMode} aria-label="Days">
        <option value="every">every day</option><option value="weekdays">weekdays</option>
        <option value="weekends">weekends</option><option value="custom">these days…</option>
      </select>
    </div>
    {#if form.daysMode === 'custom'}
      <div class="row days">
        {#each DAYS as d}
          <button class="small" class:on={form.days.includes(d)} onclick={() => toggleDay(d)} aria-pressed={form.days.includes(d)}>{DAY_LABEL[d]}</button>
        {/each}
      </div>
    {/if}

    <label class="check"><input type="checkbox" bind:checked={form.useRange} /> Only between certain dates each year</label>
    {#if form.useRange}
      <div class="sentence">
        <span class="lead">From</span>
        <select bind:value={form.fromM} aria-label="From month">{#each MONTHS as m, i}<option value={i + 1}>{m}</option>{/each}</select>
        <input type="number" min="1" max="31" bind:value={form.fromD} aria-label="From day" />
        <span>to</span>
        <select bind:value={form.toM} aria-label="To month">{#each MONTHS as m, i}<option value={i + 1}>{m}</option>{/each}</select>
        <input type="number" min="1" max="31" bind:value={form.toD} aria-label="To day" />
      </div>
    {/if}

    <div class="sentence">
      <span class="lead">Play</span>
      {#if playlists.length}
        <select bind:value={form.playlist} aria-label="Playlist">
          {#each playlists as p}<option value={p.name}>{p.name}</option>{/each}
        </select>
      {:else}
        <span class="muted">No playlists yet. <a href="#/playlists/new">Make one</a>.</span>
      {/if}
    </div>
    {#if outputs.length > 1}
      <div class="sentence">
        <span class="lead">On</span>
        <select bind:value={form.output} aria-label="Speaker">
          <option value="">the default speaker</option>
          {#each outputs as o}<option value={o.id}>{o.name}</option>{/each}
        </select>
      </div>
      {#if form.output && form.output !== 'dac'}
        <div class="sentence">
          <span>If it's not available, play on</span>
          <select bind:value={form.fallback} aria-label="Fallback speaker">
            {#each outputs.filter((o) => o.id !== form.output) as o}<option value={o.id}>{o.name}</option>{/each}
          </select>
        </div>
      {/if}
    {/if}
    <div class="row">
      <label class="check"><input type="checkbox" bind:checked={form.shuffle} /> Shuffle</label>
      <label class="check"><input type="checkbox" bind:checked={form.repeat} /> Repeat</label>
    </div>
    <label class="vol"><span class="muted small">Volume {form.volume}%</span>
      <input type="range" min="0" max="100" bind:value={form.volume} /></label>

    <details>
      <summary>Fades</summary>
      <div class="sentence">
        <span>Fade in over</span><input type="number" min="0" max="300" bind:value={form.fadeIn} aria-label="Fade in seconds" /><span>sec, fade out over</span>
        <input type="number" min="0" max="300" bind:value={form.fadeOut} aria-label="Fade out seconds" /><span>sec</span>
      </div>
    </details>

    <label class="check"><input type="checkbox" bind:checked={form.enabled} /> Schedule is on</label>
  </section>

  <section class="card">
    <h2>Next 7 days</h2>
    {#if previewError}
      <p class="warn">{previewError}</p>
    {:else if preview}
      <ul class="list">
        {#each preview as d}
          <li>
            <span class="day">{fmtDate(d.date)}</span>
            <span class="grow">
              {#each d.windows as w}
                {fmtTime(w.start, tz)} – {w.open_ended ? 'end of playlist' : fmtTime(w.stop, tz)}{#if w.stop_at_playlist_end && !w.open_ended}<span class="muted"> or end of playlist</span>{/if}
                {#if w.quiet_hours}<span class="warn"> (runs into quiet hours)</span>{/if}
              {:else}
                {#if d.warnings.length}<span class="warn">{d.warnings[0].message}</span>{:else}<span class="muted">—</span>{/if}
              {/each}
            </span>
          </li>
        {/each}
      </ul>
    {/if}
  </section>

  <div class="row actions">
    <button class="primary grow" onclick={save} disabled={saving}>Save</button>
    {#if form.id}<button class="danger" onclick={remove}>Delete</button>{/if}
  </div>
{/if}

<style>
  .head { margin-bottom: 8px; }
  .head h1 { margin: 0; }
  .wide { width: 100%; }
  .sentence { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
  .lead { font-weight: 700; min-width: 3.2em; }
  .days button.on { background: var(--accent); color: var(--accent-text); border-color: var(--accent); }
  .vol { display: block; }
  details summary { min-height: var(--tap); display: flex; align-items: center; cursor: pointer; color: var(--muted); }
  .day { width: 7.5em; flex: none; font-weight: 600; }
  .warn { color: var(--warn); }
  .actions { position: sticky; bottom: calc(70px + env(safe-area-inset-bottom)); }
</style>
