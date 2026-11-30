<script>
  // Where the sound goes (DESIGN.md §7.6 "Speaker", §12): output for
  // manual Play, test sound, Bluetooth pairing, DAC model.
  import { live } from '../lib/live.svelte.js'
  import { api, enc } from '../lib/api.js'
  import { ask } from '../lib/ask.svelte.js'

  let out = $state(null)
  let off = $state(false)
  let bt = $state(null)
  let error = $state('')
  let notice = $state('')
  let busy = $state('')
  let dacChoice = $state('')

  async function load() {
    try {
      out = await api.get('/outputs')
      if (!dacChoice && out.dac) dacChoice = out.dac.current
      if (out.bluetooth) bt = await api.get('/bluetooth')
    } catch (e) {
      if (e.status === 501) off = true
      else error = e.message
    }
  }
  $effect(() => { live.changes; load() })

  async function run(label, fn) {
    error = ''
    notice = ''
    busy = label
    try { await fn() } catch (e) { error = e.message } finally { busy = ''; load() }
  }

  const setDefault = (id) => run('default', () => api.put('/outputs/default', { id }))
  const test = (o) => run('test:' + o.id, async () => {
    await api.post('/outputs/test', { id: o.id })
    notice = `Playing the test sound on ${o.name}…`
  })

  async function scan() {
    await run('scan', () => api.post('/bluetooth/scan'))
    // Results arrive over ~15 s; poll a few times.
    for (let i = 0; i < 8; i++) {
      await new Promise((r) => setTimeout(r, 2500))
      bt = await api.get('/bluetooth').catch(() => bt)
      if (!bt?.scanning) break
    }
  }
  const pair = (d) => run('pair:' + d.address, async () => {
    await api.post(`/bluetooth/${enc(d.address)}/pair`)
    notice = `Paired with ${d.name || d.address}. It's now a speaker choice above.`
  })
  const connect = (d) => run('connect:' + d.address, () => api.post(`/bluetooth/${enc(d.address)}/connect`))
  async function forget(d) {
    if (!(await ask(`Forget “${d.name || d.address}”? Schedules set to play on it will use their fallback.`, { ok: 'Forget', danger: true }))) return
    run('forget:' + d.address, () => api.del(`/bluetooth/${enc(d.address)}`))
  }

  async function saveDAC() {
    if (dacChoice === out.dac.current) return
    const label = out.dac.options.find((o) => o.name === dacChoice)?.label
    if (!(await ask(`Switch the DAC to “${label}”? It takes effect after a reboot.`, { ok: 'Switch' }))) return
    run('dac', () => api.put('/outputs/dac', { overlay: dacChoice }))
  }
  async function reboot() {
    if (!(await ask('Reboot the music box now? Music stops and it’s back in about a minute.', { ok: 'Reboot' }))) return
    run('reboot', async () => {
      await api.post('/system/reboot')
      notice = 'Rebooting… this page reconnects when it’s back.'
    })
  }

  const kindIcon = { dac: '🔊', usb: '🎧', hdmi: '📺', headphones: '🎧', bluetooth: '🛜' }
  const speakers = $derived((bt?.devices ?? []).filter((d) => d.speaker))
</script>

{#if !off}
  <section class="card stack">
    <h2>Speaker</h2>
    {#if error}<div class="banner error">{error}</div>{/if}
    {#if notice}<div class="banner">{notice}</div>{/if}
    {#if !out}
      <p class="muted">Loading…</p>
    {:else}
      <p class="muted small">Where “Play” sends the music. Each schedule can choose its own speaker too.</p>
      {#if !out.outputs.length}
        <p class="muted">No outputs found. Check the DAC below.</p>
      {/if}
      <ul class="list">
        {#each out.outputs as o (o.id)}
          <li>
            <label class="check grow">
              <input type="radio" name="out" checked={o.default} onchange={() => setDefault(o.id)} disabled={busy !== ''} />
              <span class="ellipsis">{kindIcon[o.kind] ?? '🔈'} {o.name}{#if !o.available}<span class="muted small"> · not connected</span>{/if}</span>
            </label>
            <button class="small" onclick={() => test(o)} disabled={busy !== ''}>{busy === 'test:' + o.id ? '…' : 'Test'}</button>
          </li>
        {/each}
      </ul>
      {#if out.pending_restart}
        <p class="muted small">New speakers become available when the music stops.</p>
      {/if}

      {#if out.bluetooth}
        <h3>Bluetooth speakers</h3>
        {#if speakers.length}
          <ul class="list">
            {#each speakers as d (d.address)}
              <li>
                <span class="grow ellipsis">{d.name || d.address}
                  <span class="muted small">{d.paired ? (d.connected ? ' · connected' : ' · paired') : ''}</span></span>
                {#if !d.paired}
                  <button class="small primary" onclick={() => pair(d)} disabled={busy !== ''}>{busy === 'pair:' + d.address ? 'Pairing…' : 'Pair'}</button>
                {:else}
                  {#if !d.connected}<button class="small" onclick={() => connect(d)} disabled={busy !== ''}>{busy === 'connect:' + d.address ? '…' : 'Connect'}</button>{/if}
                  <button class="small danger" onclick={() => forget(d)} disabled={busy !== ''}>Forget</button>
                {/if}
              </li>
            {/each}
          </ul>
        {/if}
        <button class="small" onclick={scan} disabled={busy !== '' || bt?.scanning}>{bt?.scanning ? 'Looking for speakers…' : 'Find speakers'}</button>
        <p class="muted small">Put the speaker in pairing mode first. Bluetooth and Wi-Fi share one radio, so music may stutter during uploads.</p>
      {/if}

      {#if out.dac}
        <h3>DAC</h3>
        <div class="row">
          <select bind:value={dacChoice} class="grow" aria-label="DAC model">
            {#each out.dac.options as o}<option value={o.name}>{o.label}</option>{/each}
          </select>
          <button onclick={saveDAC} disabled={busy !== '' || dacChoice === out.dac.current}>Switch</button>
        </div>
        {#if out.dac.reboot_needed}
          <div class="banner">The DAC change takes effect after a reboot. <button class="link" onclick={reboot}>Reboot now</button></div>
        {/if}
      {/if}
    {/if}
  </section>
{/if}

<style>
  h3 { font-size: 1rem; margin: 12px 0 0; }
</style>
