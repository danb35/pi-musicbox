<script>
  import { live } from '../lib/live.svelte.js'
  import { api, enc } from '../lib/api.js'

  let wifi = $state(null)
  let error = $state('')
  let notice = $state('')
  let networks = $state(null)
  let scanning = $state(false)
  let pick = $state(null) // {ssid, secured}
  let psk = $state('')
  let manual = $state(false)
  let hotspot = $state({ ssid: '', psk: '' })
  let showPsk = $state(false)

  async function load() {
    try {
      wifi = await api.get('/wifi')
      if (!hotspot.ssid) hotspot = { ...wifi.hotspot }
    } catch (e) {
      error = e.status === 501 ? '' : e.message
      wifi = e.status === 501 ? false : wifi
    }
  }
  $effect(() => { live.changes; load() })

  const st = $derived(wifi?.status)
  const host = $derived(live.status?.hostname || location.hostname)

  async function scan() {
    scanning = true
    error = ''
    try { networks = await api.get('/wifi/scan') } catch (e) { error = e.message } finally { scanning = false }
  }

  function choose(n) {
    pick = { ssid: n.ssid, secured: !!n.security }
    psk = ''
    manual = false
  }

  async function join() {
    error = ''
    const ssid = pick.ssid.trim()
    if (!ssid) { error = 'Enter the network name.'; return }
    if (pick.secured && (psk.length < 8 || psk.length > 63)) { error = 'Wi-Fi passwords are 8–63 characters.'; return }
    if (!confirm(`The music box will now join “${ssid}”.\n\nReconnect your phone to “${ssid}” and go to http://${host}.local\n\nIf it can't join within 30 seconds it goes back to how it was.`)) return
    try {
      await api.post('/wifi/connect', { ssid, psk: pick.secured ? psk : '' })
      notice = `Joining “${ssid}”… Reconnect your phone to “${ssid}”, then open http://${host}.local`
      pick = null
    } catch (e) { error = e.message }
  }

  async function forget(k) {
    const current = st?.connection === k.name
    if (!confirm(`Forget “${k.ssid || k.name}”?${current ? ' The music box is connected to it now and will drop off it.' : ''}`)) return
    try { await api.del('/wifi/known/' + enc(k.name)); load() } catch (e) { error = e.message }
  }

  async function saveHotspot() {
    error = ''
    if (hotspot.psk.length < 8) { error = 'The hotspot password needs at least 8 characters.'; return }
    if (st?.mode === 'hotspot' && !confirm('The hotspot restarts with the new settings; phones on it have to reconnect.')) return
    try { await api.put('/wifi/hotspot', hotspot); notice = 'Hotspot settings saved.' } catch (e) { error = e.message }
  }

  async function startHotspot() {
    if (!confirm(`Start the setup hotspot “${wifi.hotspot.ssid}” now? The music box leaves ${st?.ssid ? '“' + st.ssid + '”' : 'its network'}; join the hotspot (password “${wifi.hotspot.psk}”) and go to http://10.42.0.1/`)) return
    try { await api.post('/wifi/hotspot/start'); notice = `Starting hotspot “${wifi.hotspot.ssid}”…` } catch (e) { error = e.message }
  }

  const bars = (s) => (s >= 70 ? '▂▄▆█' : s >= 45 ? '▂▄▆' : s >= 20 ? '▂▄' : '▂')
</script>

{#if wifi !== false}
  <section class="card stack">
    <h2>Wi-Fi</h2>
    {#if error}<div class="banner error">{error}</div>{/if}
    {#if notice}<div class="banner">{notice}</div>{/if}
    {#if wifi?.last_error}<div class="banner error">Last attempt failed: {wifi.last_error}</div>{/if}

    {#if !wifi}
      <p class="muted">Loading…</p>
    {:else}
      <p>
        {#if wifi.joining}Joining “{wifi.joining}”…
        {:else if st.mode === 'client'}Connected to <strong>{st.ssid}</strong> <span class="muted">{bars(st.signal)} {st.signal}% · {st.ip}</span>
        {:else if st.mode === 'hotspot'}Setup hotspot <strong>{st.ssid}</strong> is on. Phones can join it and open http://10.42.0.1/
        {:else if st.mode === 'connecting'}Connecting…
        {:else}Not connected. If no saved network comes back, the setup hotspot starts on its own.{/if}
      </p>

      {#if wifi.known.length}
        <h3>Saved networks</h3>
        <ul class="list">
          {#each wifi.known as k (k.uuid)}
            <li>
              <span class="grow ellipsis">{k.ssid || k.name}{#if st.connection === k.name}<span class="muted"> · connected</span>{/if}</span>
              <button class="small danger" onclick={() => forget(k)}>Forget</button>
            </li>
          {/each}
        </ul>
      {/if}

      <h3>Join a network</h3>
      {#if pick}
        <div class="stack">
          {#if manual}
            <input type="text" placeholder="Network name" bind:value={pick.ssid} class="wide" aria-label="Network name" autocapitalize="off" />
            <label class="check"><input type="checkbox" bind:checked={pick.secured} /> Needs a password</label>
          {:else}
            <p><strong>{pick.ssid}</strong></p>
          {/if}
          {#if pick.secured}
            <input type="password" placeholder="Wi-Fi password" bind:value={psk} class="wide" aria-label="Wi-Fi password" autocomplete="off" />
          {/if}
          <div class="row">
            <button class="primary" onclick={join}>Join</button>
            <button onclick={() => (pick = null)}>Cancel</button>
          </div>
        </div>
      {:else}
        <div class="row">
          <button onclick={scan} disabled={scanning}>{scanning ? 'Looking…' : 'Find networks'}</button>
          <button class="link" onclick={() => { pick = { ssid: '', secured: true }; manual = true; psk = '' }}>Enter name</button>
        </div>
        {#if networks}
          {#if !networks.length}
            <p class="muted small">No networks found{st.mode === 'hotspot' ? ' (searching is limited while the hotspot is on; use “Enter name”)' : ''}.</p>
          {:else}
            <ul class="list">
              {#each networks as n (n.ssid)}
                <li>
                  <button class="link grow left" onclick={() => choose(n)}>
                    {n.ssid}{#if n.in_use}<span class="muted"> · connected</span>{/if}
                  </button>
                  <span class="muted small">{n.security ? '🔒' : 'open'} {bars(n.signal)}</span>
                </li>
              {/each}
            </ul>
          {/if}
        {/if}
      {/if}

      <h3>Setup hotspot</h3>
      <p class="muted small">Starts on its own when no saved network works, so you can always reach the music box from a phone standing next to it.</p>
      <label>Name<br /><input type="text" bind:value={hotspot.ssid} class="wide" maxlength="32" /></label>
      <label>Password<br />
        <span class="row"><input type={showPsk ? 'text' : 'password'} bind:value={hotspot.psk} class="grow" maxlength="63" autocomplete="off" />
          <button class="small" onclick={() => (showPsk = !showPsk)}>{showPsk ? 'Hide' : 'Show'}</button></span>
      </label>
      <div class="row">
        <button onclick={saveHotspot}>Save hotspot</button>
        {#if st.mode !== 'hotspot'}<button class="link" onclick={startHotspot}>Start hotspot now</button>{/if}
      </div>
    {/if}
  </section>
{/if}

<style>
  h3 { font-size: 1rem; margin: 12px 0 0; }
  .wide { width: 100%; }
  .left { justify-content: flex-start; text-align: left; color: var(--text); font-weight: 500; min-height: var(--tap); }
</style>
