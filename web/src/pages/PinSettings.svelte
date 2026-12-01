<script>
  // Settings → PIN (§8.3): set, change or remove; log this phone out.
  import { api } from '../lib/api.js'
  import { auth, refreshAuth } from '../lib/auth.svelte.js'
  import { ask } from '../lib/ask.svelte.js'

  let pin = $state('')
  let again = $state('')
  let error = $state('')
  let notice = $state('')
  refreshAuth()

  async function save() {
    error = notice = ''
    if (!/^[0-9]{4,8}$/.test(pin)) { error = 'Use 4–8 digits.'; return }
    if (pin !== again) { error = "The two PINs don't match."; return }
    try {
      await api.put('/auth/pin', { pin })
      pin = again = ''
      notice = 'PIN saved. Other phones will need it to change anything.'
      refreshAuth()
    } catch (e) { error = e.message }
  }
  async function remove() {
    if (!(await ask('Turn the PIN off? Anyone on the network (or the hotspot) can then change everything.', { ok: 'Turn off', danger: true }))) return
    try { await api.put('/auth/pin', { pin: '' }); notice = 'PIN turned off.'; refreshAuth() } catch (e) { error = e.message }
  }
  async function logout() {
    await api.post('/auth/logout').catch(() => {})
    refreshAuth()
    notice = 'Logged out on this phone.'
  }
</script>

<section class="card stack">
  <h2>PIN</h2>
  {#if error}<div class="banner error">{error}</div>{/if}
  {#if notice}<div class="banner">{notice}</div>{/if}
  <p class="muted small">
    {#if auth.pinSet}A PIN is set. Anyone can see what's playing; changing anything needs the PIN.
    {:else}No PIN: anyone on your Wi-Fi (or the setup hotspot) can use the music box. Set one to stop others changing things.{/if}
  </p>
  <div class="row">
    <input type="password" inputmode="numeric" pattern="[0-9]*" maxlength="8" placeholder={auth.pinSet ? 'New PIN' : 'PIN (4–8 digits)'} bind:value={pin} class="grow" aria-label="New PIN" autocomplete="new-password" />
    <input type="password" inputmode="numeric" pattern="[0-9]*" maxlength="8" placeholder="Again" bind:value={again} class="grow" aria-label="Repeat PIN" autocomplete="new-password" />
  </div>
  <div class="row">
    <button onclick={save}>{auth.pinSet ? 'Change PIN' : 'Set PIN'}</button>
    {#if auth.pinSet}
      <button class="danger" onclick={remove}>Turn off</button>
      <button class="link" onclick={logout}>Log out of this phone</button>
    {/if}
  </div>
</section>
