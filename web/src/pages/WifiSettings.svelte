<script>
  import { ask } from '../lib/ask.svelte.js'
  import { live } from '../lib/live.svelte.js'
  import { api, enc } from '../lib/api.js'
  import JoinNetwork from './JoinNetwork.svelte'

  let wifi = $state(null)
  let error = $state('')
  let notice = $state('')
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

  async function forget(k) {
    const current = st?.connection === k.name
    if (!(await ask(`Forget “${k.ssid || k.name}”?${current ? ' The music box is connected to it now and will drop off it.' : ''}`, { ok: 'Forget', danger: true }))) return
    try { await api.del('/wifi/known/' + enc(k.name)); load() } catch (e) { error = e.message }
  }

  async function saveHotspot() {
    error = ''
    if (hotspot.psk.length < 8) { error = 'The hotspot password needs at least 8 characters.'; return }
    if (st?.mode === 'hotspot' && !(await ask('The hotspot restarts with the new settings; phones on it have to reconnect.', { ok: 'Save' }))) return
    try { await api.put('/wifi/hotspot', hotspot); notice = 'Hotspot settings saved.' } catch (e) { error = e.message }
  }

  async function startHotspot() {
    if (!(await ask(`Start the setup hotspot “${wifi.hotspot.ssid}” now? The music box leaves ${st?.ssid ? '“' + st.ssid + '”' : 'its network'}; join the hotspot (password “${wifi.hotspot.psk}”) and go to http://10.42.0.1/`, { ok: 'Start hotspot' }))) return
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
      <JoinNetwork onJoined={(ssid, host) => (notice = `Joining “${ssid}”… Reconnect your phone to “${ssid}”, then open http://${host}.local`)} />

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
</style>
