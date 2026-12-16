<script>
  import { live } from '../lib/live.svelte.js'
  import { api } from '../lib/api.js'
  import { fmtTime, fmtDay } from '../lib/format.js'
  import { ask } from '../lib/ask.svelte.js'
  import PowerChart from './PowerChart.svelte'

  let pw = $state(null)
  let off = $state(false)
  let history = $state(null)
  let set = $state(null)
  let error = $state('')
  let saved = $state(false)

  const tz = $derived(live.status?.timezone)

  async function load() {
    try {
      pw = await api.get('/power')
    } catch (e) {
      if (e.status === 501) off = true
      else error = e.message
    }
  }
  $effect(() => { live.changes; load() })
  $effect(() => {
    api.get('/power/history?days=7').then((h) => (history = h)).catch(() => {})
    api.get('/power/settings').then((s) => (set = s)).catch(() => {})
  })

  const hasSoC = $derived(history?.points.some((p) => p.soc != null))
  const refs = $derived(hasSoC && set ? [
    { y: set.policy.conserve_pct, label: 'conserve' },
    { y: set.policy.skip_pct, label: 'skip shows' },
  ] : [])

  const LEVEL = {
    normal: 'Normal: schedules run as set.',
    conserve: 'Saving power: shows are quieter and shorter.',
    skip: 'Low battery: scheduled shows are paused.',
    shutdown: 'Battery critical: shutting down.',
  }

  async function save() {
    error = ''
    saved = false
    if (set.policy.shutdown_enabled === false && !(await ask('Turn off automatic shutdown? The battery’s own protection will then cut power abruptly when it’s empty, which is hard on the SD card.', { ok: 'Turn off', danger: true }))) {
      set.policy.shutdown_enabled = true
      return
    }
    try {
      set = await api.put('/power/settings', set)
      saved = true
      load()
    } catch (e) { error = e.message }
  }

  // Percent fields stored as fractions.
  const pct = (f) => Math.round((f ?? 0) * 100)
</script>

<div class="row head">
  <a href="#/settings" class="button small">‹ Settings</a>
  <h1 class="grow">Battery</h1>
</div>
{#if error}<div class="banner error">{error}</div>{/if}

{#if off}
  <section class="card"><p class="muted">Battery monitoring is turned off on this music box.</p></section>
{:else if !pw}
  <p class="empty">Loading…</p>
{:else}
  <section class="card stack">
    {#if !pw.present}
      <h2>No battery monitor</h2>
      {#if pw.monitor === 'none'}
        <p class="muted">Battery monitoring is set to “none”: schedules run as set, with no low-battery protection.</p>
      {:else if pw.missing}
        <div class="banner error">The battery sensor isn't answering, so low-battery protection is off: shows won't be shortened or skipped, and the music box won't shut down before the battery runs out.</div>
        <p class="muted">Check its wiring and the 3.3 V supply to it (DESIGN §3.1). It's found again automatically within a minute. If it was removed on purpose, set Battery monitor to None below.{pw.error ? ` (${pw.error})` : ''}</p>
      {:else}
        <p class="muted">No INA226 monitor is answering{pw.error ? `: ${pw.error}` : ''}. Schedules run as set, with no low-battery protection. Check the wiring (DESIGN §3.1); it's found automatically within a minute of being connected.</p>
      {/if}
    {:else}
      <div class="row big">
        <span class="pct">{pw.percent != null ? pw.percent + '%' : 'Estimating…'}</span>
        <span class="muted">{pw.charging ? '⚡ Charging' : pw.amps > 0.05 ? 'In use' : 'Resting'}</span>
      </div>
      {#if pw.estimating}
        <p class="muted small">The charge is known after the first full charge from solar. Until then only the voltage is used to protect the battery.</p>
      {/if}
      <p class:warn={pw.level !== 'normal'}>{LEVEL[pw.level]}{pw.reason ? ` (${pw.reason})` : ''}</p>
      {#each pw.warnings as w}<div class="banner">{w}</div>{/each}
      <dl class="grid">
        <dt>Voltage</dt><dd>{pw.volts.toFixed(2)} V</dd>
        <dt>Current</dt><dd>{Math.abs(pw.amps).toFixed(2)} A {pw.amps < 0 ? 'in' : 'out'}</dd>
        <dt>Power</dt><dd>{Math.abs(pw.watts).toFixed(1)} W</dd>
        {#if pw.temp_c != null}<dt>Temperature</dt><dd>{pw.temp_c.toFixed(1)} °C</dd>{/if}
        {#if pw.amp_on != null}<dt>Amplifier</dt><dd>{pw.amp_on ? 'On' : 'Off'}</dd>{/if}
      </dl>
    {/if}
  </section>

  <section class="card">
    <h2>{hasSoC ? 'Charge' : 'Voltage'}, last 7 days</h2>
    {#if history}
      <PowerChart points={history.points} metric={hasSoC ? 'soc' : 'v'} {tz} {refs} />
      {#if history.shows.length}
        <h3>Shows</h3>
        <table>
          <thead><tr><th>When</th><th>Charge</th><th class="num">Used</th></tr></thead>
          <tbody>
            {#each [...history.shows].reverse() as s}
              <tr>
                <td>{fmtDay(s.start, tz)} {fmtTime(s.start, tz)}<div class="muted small">{s.name}</div></td>
                <td class="nowrap">{s.soc_start != null ? `${Math.round(s.soc_start)}% → ${Math.round(s.soc_end)}%` : '—'}</td>
                <td class="num">{s.wh} Wh</td>
              </tr>
            {/each}
          </tbody>
        </table>
      {/if}
    {:else}
      <p class="muted">Loading…</p>
    {/if}
  </section>

  {#if set}
    <section class="card stack">
      <h2>Settings</h2>
      {#if saved}<div class="banner">Saved.</div>{/if}
      <label>Battery monitor<br />
        <select bind:value={set.monitor}>
          <option value="auto">Automatic (use an INA226 if one is connected)</option>
          <option value="ina226">INA226</option>
          <option value="none">None</option>
        </select>
      </label>
      <div class="row">
        <label>Capacity<br /><input type="number" step="1" min="1" bind:value={set.battery.capacity_ah} /> Ah</label>
        <label>Absorption<br /><input type="number" step="0.1" bind:value={set.battery.absorption_v} /> V</label>
        <label>Float<br /><input type="number" step="0.1" bind:value={set.battery.float_v} /> V</label>
      </div>
      <p class="muted small">Absorption and float are the charge controller's voltages; the charge estimate resets to 100% when the battery is held there.</p>
      <h3>Low battery</h3>
      <div class="row">
        <label>Save power at<br /><input type="number" min="1" max="99" bind:value={set.policy.conserve_pct} /> %</label>
        <label>Skip shows at<br /><input type="number" min="1" max="99" bind:value={set.policy.skip_pct} /> %</label>
        <label>Shut down at<br /><input type="number" min="0" max="99" bind:value={set.policy.shutdown_pct} /> %</label>
      </div>
      <div class="row">
        <label>Saving power: volume<br /><input type="number" min="10" max="100" step="5" value={pct(set.policy.conserve_volume)} oninput={(e) => (set.policy.conserve_volume = e.target.value / 100)} /> %</label>
        <label>length<br /><input type="number" min="10" max="100" step="5" value={pct(set.policy.conserve_length)} oninput={(e) => (set.policy.conserve_length = e.target.value / 100)} /> %</label>
      </div>
      <label class="check"><input type="checkbox" bind:checked={set.policy.shutdown_enabled} /> Shut down cleanly before the battery runs out</label>
      <details>
        <summary>Advanced</summary>
        <div class="stack">
          <label class="check"><input type="checkbox" bind:checked={set.invert_current} /> Monitor wired the other way round (charging shows as “out”)</label>
          <div class="row">
            <label>Shunt<br /><input type="number" step="0.0001" bind:value={set.shunt_ohms} /> Ω</label>
            <label>I²C address<br /><input type="number" min="64" max="79" bind:value={set.address} /></label>
          </div>
          <div class="row">
            <label>Voltage floor, resting<br /><input type="number" step="0.1" bind:value={set.policy.resting_floor_v} /> V</label>
            <label>under load<br /><input type="number" step="0.1" bind:value={set.policy.loaded_floor_v} /> V</label>
            <label>Shut down below<br /><input type="number" step="0.1" bind:value={set.policy.shutdown_v} /> V</label>
          </div>
        </div>
      </details>
      <button class="primary" onclick={save}>Save battery settings</button>
    </section>
  {/if}
{/if}

<style>
  .head { margin-bottom: 8px; }
  .head h1 { margin: 0; }
  .big { align-items: baseline; }
  .pct { font-size: 2.4rem; font-weight: 700; line-height: 1; }
  .warn { color: var(--warn); font-weight: 600; }
  .grid { display: grid; grid-template-columns: auto 1fr; gap: 4px 16px; margin: 0; }
  .grid dt { color: var(--muted); }
  .grid dd { margin: 0; font-variant-numeric: tabular-nums; }
  h3 { font-size: 1rem; margin: 14px 0 6px; }
  table { width: 100%; border-collapse: collapse; font-size: 0.92rem; }
  th { text-align: left; color: var(--muted); font-weight: 500; padding: 4px 0; }
  td { padding: 6px 0; border-top: 1px solid var(--line); vertical-align: top; }
  .num { text-align: right; font-variant-numeric: tabular-nums; white-space: nowrap; }
  .nowrap { white-space: nowrap; padding-right: 8px; }
  details summary { min-height: var(--tap); display: flex; align-items: center; cursor: pointer; color: var(--muted); }
</style>
