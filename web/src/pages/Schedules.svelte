<script>
  import { live } from '../lib/live.svelte.js'
  import { api } from '../lib/api.js'
  import { describeSchedule, fmtTime, fmtDay } from '../lib/format.js'
  import ScheduleEditor from './ScheduleEditor.svelte'

  let { arg } = $props()

  let schedules = $state(null)
  let preview = $state([])
  let error = $state('')
  let note = $state('')

  const tz = $derived(live.status?.timezone)

  async function load() {
    try {
      ;[schedules, preview] = await Promise.all([api.get('/schedules'), api.get('/schedules/preview?days=7')])
    } catch (e) { error = e.message }
  }
  $effect(() => { live.changes; if (!arg) load() })

  // Next couple of upcoming windows per schedule, from the preview.
  function upcoming(id) {
    const now = Date.now()
    return preview.flatMap((d) => d.windows).filter((w) => w.schedule_id === id && new Date(w.stop) > now).slice(0, 2)
  }
  const flags = (id) => {
    const ws = preview.flatMap((d) => d.windows).filter((w) => w.schedule_id === id)
    return { overlaps: ws.some((w) => w.overlaps), quiet: ws.some((w) => w.quiet_hours) }
  }
  const warning = (id) => live.status?.warnings.find((w) => w.schedule_id === id)?.message

  async function toggle(sc) {
    error = ''
    try { await api.put('/schedules/' + sc.id, { ...sc, id: undefined, enabled: !sc.enabled }); load() } catch (e) { error = e.message }
  }
  async function runNow(sc) {
    error = ''
    try {
      await api.post(`/schedules/${sc.id}/run`)
      note = `Playing “${sc.playlist}” now. The schedule takes over again at its next start or stop.`
    } catch (e) { error = e.message }
  }
</script>

{#if arg}
  <ScheduleEditor {arg} />
{:else}
  <div class="row head">
    <h1 class="grow">Schedules</h1>
    <a class="button primary" href="#/schedules/new">＋ New</a>
  </div>
  {#if error}<div class="banner error">{error}</div>{/if}
  {#if note}<div class="banner">{note} <a href="#/home">Home</a></div>{/if}

  {#if !schedules}
    <p class="empty">Loading…</p>
  {:else if !schedules.length}
    <section class="card"><p class="empty">No schedules yet. Make one to play music automatically, e.g. every evening at sunset.</p></section>
  {:else}
    {#each schedules as sc (sc.id)}
      {@const f = flags(sc.id)}
      <section class="card" class:off={!sc.enabled}>
        <div class="row">
          <a class="grow title" href={'#/schedules/' + sc.id}><h2 class="ellipsis">{sc.name}</h2></a>
          <label class="switch" aria-label={sc.enabled ? 'Turn off' : 'Turn on'}>
            <input type="checkbox" checked={sc.enabled} onchange={() => toggle(sc)} />
            <span>{sc.enabled ? 'On' : 'Off'}</span>
          </label>
        </div>
        <p>{describeSchedule(sc)} <span class="muted">Plays “{sc.playlist}”.</span></p>
        {#if warning(sc.id)}<p class="warn small">⚠ {warning(sc.id)}</p>{/if}
        {#if sc.enabled}
          {#each upcoming(sc.id) as w}
            <p class="small muted when">{fmtDay(w.start, tz)} {fmtTime(w.start, tz)} – {w.open_ended ? 'end of playlist' : fmtTime(w.stop, tz)}</p>
          {:else}
            <p class="small muted">Doesn't play in the next 7 days.</p>
          {/each}
          {#if f.overlaps}<p class="warn small">⚠ Overlaps another schedule; the one that starts later wins.</p>{/if}
          {#if f.quiet}<p class="warn small">⚠ Runs into quiet hours, when it won't play.</p>{/if}
        {/if}
        <div class="row">
          <a class="button small" href={'#/schedules/' + sc.id}>Edit</a>
          <button class="small" onclick={() => runNow(sc)}>▶ Run now</button>
        </div>
      </section>
    {/each}
  {/if}
{/if}

<style>
  .head { margin-bottom: 8px; }
  .head h1 { margin: 0; }
  .title { color: inherit; text-decoration: none; }
  .title h2 { margin: 0; }
  .off { opacity: 0.65; }
  .when { margin: 0; }
  .warn { color: var(--warn); margin: 4px 0; }
  .switch { display: inline-flex; align-items: center; gap: 6px; min-height: var(--tap); font-weight: 600; }
</style>
