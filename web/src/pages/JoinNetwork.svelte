<script>
  import { ask } from '../lib/ask.svelte.js'
  // Pick a Wi-Fi network from a scan (or type a hidden one) and join it.
  // Used on Home when the setup hotspot is on (the captive portal) and in
  // Settings.
  import { live } from '../lib/live.svelte.js'
  import { api } from '../lib/api.js'
  import { fmtTime } from '../lib/format.js'

  let { autoScan = false, onJoined = () => {} } = $props()

  let result = $state(null) // {networks, scanned_at, cached}
  let scanning = $state(false)
  let error = $state('')
  let pick = $state(null) // {ssid, secured, manual}
  let psk = $state('')
  let showPsk = $state(false)

  const host = $derived(live.status?.hostname || location.hostname.replace(/\.local$/, ''))
  const tz = $derived(live.status?.timezone)

  async function scan() {
    scanning = true
    error = ''
    try { result = await api.get('/wifi/scan') } catch (e) { error = e.message } finally { scanning = false }
  }
  $effect(() => { if (autoScan) scan() })

  function choose(n) {
    pick = { ssid: n.ssid, secured: !!n.security, manual: false }
    psk = ''
  }
  function other() {
    pick = { ssid: '', secured: true, manual: true }
    psk = ''
  }

  async function join() {
    error = ''
    const ssid = pick.ssid.trim()
    if (!ssid) { error = 'Enter the network name.'; return }
    if (pick.secured && (psk.length < 8 || psk.length > 63)) { error = 'Wi-Fi passwords are 8–63 characters.'; return }
    if (!(await ask(`The music box will now join “${ssid}”.\n\nReconnect your phone to “${ssid}” and go to http://${host}.local\n\nIf it can't join within 30 seconds it goes back to how it was.`, { ok: `Join ${ssid}` }))) return
    try {
      await api.post('/wifi/connect', { ssid, psk: pick.secured ? psk : '' })
      onJoined(ssid, host)
      pick = null
    } catch (e) { error = e.message }
  }

  const bars = (s) => (s >= 70 ? '▂▄▆█' : s >= 45 ? '▂▄▆' : s >= 20 ? '▂▄' : '▂')
</script>

{#if error}<div class="banner error">{error}</div>{/if}

{#if pick}
  <div class="stack">
    {#if pick.manual}
      <input type="text" placeholder="Network name" bind:value={pick.ssid} class="wide big" aria-label="Network name" autocapitalize="off" autocorrect="off" />
      <label class="check"><input type="checkbox" bind:checked={pick.secured} /> Needs a password</label>
    {:else}
      <p><strong>{pick.ssid}</strong></p>
    {/if}
    {#if pick.secured}
      <input type={showPsk ? 'text' : 'password'} placeholder="Wi-Fi password" bind:value={psk} class="wide big" aria-label="Wi-Fi password"
        autocomplete="off" autocapitalize="off" autocorrect="off" spellcheck="false" />
      <label class="check"><input type="checkbox" bind:checked={showPsk} /> Show password</label>
    {/if}
    <div class="row">
      <button class="primary grow" onclick={join}>Join</button>
      <button onclick={() => (pick = null)}>Cancel</button>
    </div>
  </div>
{:else}
  {#if scanning && !result}
    <p class="muted">Looking for networks…</p>
  {:else if result}
    {#if !result.networks.length}
      <p class="muted">No networks found.</p>
    {:else}
      <ul class="list">
        {#each result.networks as n (n.ssid)}
          <li>
            <button class="pick grow" onclick={() => choose(n)}>
              <span class="ellipsis">{n.ssid}</span>{#if n.in_use}<span class="muted small"> · connected</span>{/if}
            </button>
            <span class="muted small sig">{n.security ? '🔒' : 'open'} {bars(n.signal)}</span>
          </li>
        {/each}
      </ul>
    {/if}
    {#if result.cached}
      <p class="muted small">Networks seen at {fmtTime(result.scanned_at, tz)}, just before the hotspot started; the music box can't search while it's running the hotspot.</p>
    {/if}
  {/if}
  <div class="row">
    <button class="small" onclick={scan} disabled={scanning}>{scanning ? 'Looking…' : result ? 'Search again' : 'Find networks'}</button>
    <button class="small" onclick={other}>Other network…</button>
  </div>
{/if}

<style>
  .wide { width: 100%; }
  .big { min-height: 56px; font-size: 1.15rem; }
  .pick {
    justify-content: flex-start;
    text-align: left;
    background: none;
    border: none;
    padding: 0;
    font-weight: 500;
    min-width: 0;
  }
  .sig { white-space: nowrap; }
</style>
