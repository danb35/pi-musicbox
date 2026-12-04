<script>
  // Settings → Protect the SD card (DESIGN.md §11): read-only root.
  import { api } from '../lib/api.js'
  import { ask } from '../lib/ask.svelte.js'
  import { restart } from '../lib/powerdown.js'

  let ro = $state(null) // {now, next}
  let busy = $state(false)
  let error = $state('')

  async function load() {
    try { ro = (await api.get('/system')).read_only ?? null } catch (e) { error = e.message }
  }
  load()

  async function set(on) {
    const msg = on
      ? 'Protect the SD card from the next restart? Music, playlists, schedules and settings keep working. Joining Wi-Fi, renaming, pairing speakers and changing the DAC are blocked until you turn this off again.'
      : 'Stop protecting the SD card from the next restart? You can then change Wi-Fi, the name, speakers and the DAC.'
    if (!(await ask(msg, { ok: on ? 'Protect' : 'Turn off' }))) return
    error = ''
    busy = true
    try { ro = await api.put('/system/readonly', { enabled: on }) } catch (e) { error = e.message } finally { busy = false }
  }
  async function restartNow() {
    error = ''
    try { await restart() } catch (e) { error = e.message }
  }
</script>

{#if ro}
  <section class="card stack">
    <h2>Protect the SD card</h2>
    {#if error}<div class="banner error">{error}</div>{/if}
    <p class="muted small">
      Read-only mode keeps the system untouched, so sudden power loss can't corrupt it. Your music, playlists,
      schedules and settings are on a separate partition and keep working.
    </p>
    <p>
      {#if ro.now && ro.next}<strong>On.</strong> Wi-Fi, the device name, speakers and the DAC can't be changed.
      {:else if ro.now}<strong>On until the next restart</strong>, then off.
      {:else if ro.next}<strong>Off until the next restart</strong>, then on.
      {:else}<strong>Off.</strong>{/if}
    </p>
    {#if !ro.available && !ro.next}
      <p class="muted small">Not available on this music box: it needs the music and settings on their own partition, which the prebuilt image provides. Installed onto an existing card, they share the system partition.</p>
    {:else}
    <div class="row">
      {#if ro.next}
        <button onclick={() => set(false)} disabled={busy}>{busy ? 'Working…' : 'Turn off'}</button>
      {:else}
        <button onclick={() => set(true)} disabled={busy}>{busy ? 'Working… (can take a few minutes)' : 'Protect the SD card'}</button>
      {/if}
      {#if ro.now !== ro.next}<button class="link" onclick={restartNow}>Restart now to apply</button>{/if}
    </div>
    {/if}
  </section>
{/if}
