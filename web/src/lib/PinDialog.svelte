<script>
  // Asks for the PIN when the API needs it (§8.3). In-page, so it works in
  // captive-portal sign-in sheets too.
  import { auth, refreshAuth } from './auth.svelte.js'
  import { live } from './live.svelte.js'

  let pin = $state('')
  let error = $state('')
  let busy = $state(false)
  let input = $state()

  $effect(() => { if (auth.needed) setTimeout(() => input?.focus(), 50) })

  async function submit(e) {
    e.preventDefault()
    error = ''
    busy = true
    try {
      const r = await fetch('/api/auth/login', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ pin }) })
      if (r.ok) {
        auth.needed = false
        pin = ''
        await refreshAuth()
        live.changes++ // refetch whatever the page was loading
      } else {
        error = (await r.json().catch(() => null))?.error || 'Wrong PIN.'
        pin = ''
      }
    } catch { error = "Can't reach the music box." } finally { busy = false }
  }
</script>

{#if auth.needed}
  <div class="backdrop" role="presentation" onclick={() => (auth.needed = false)}></div>
  <form class="box" onsubmit={submit} aria-labelledby="pin-title">
    <h2 id="pin-title">Enter the PIN</h2>
    <p class="muted small">This music box has a PIN. You can see what's playing without it; changing anything needs it.</p>
    {#if error}<p class="err">{error}</p>{/if}
    <input bind:this={input} type="password" inputmode="numeric" pattern="[0-9]*" autocomplete="current-password"
      maxlength="8" bind:value={pin} aria-label="PIN" class="pin" />
    <div class="row">
      <button class="primary grow" disabled={busy || pin.length < 4}>{busy ? '…' : 'Unlock'}</button>
      <button type="button" class="grow" onclick={() => (auth.needed = false)}>Cancel</button>
    </div>
    <p class="muted small">Forgot it? Hold the music box's button for 10 seconds, or put an empty file named <code>musicbox-reset-pin</code> on its SD card's boot partition.</p>
  </form>
{/if}

<style>
  .backdrop { position: fixed; inset: 0; background: rgb(0 0 0 / 0.45); z-index: 20; }
  .box {
    position: fixed; z-index: 21; left: 16px; right: 16px; top: 50%; transform: translateY(-50%);
    max-width: 420px; margin: 0 auto; background: var(--card); border: 1px solid var(--line);
    border-radius: var(--radius); padding: 18px; box-shadow: 0 10px 40px rgb(0 0 0 / 0.3);
  }
  .pin { width: 100%; font-size: 1.6rem; letter-spacing: 0.4em; text-align: center; margin: 8px 0 12px; min-height: 56px; }
  .err { color: var(--danger); }
</style>
