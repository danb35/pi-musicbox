<script>
  // Settings → Restart or shut down (DESIGN.md §7.6).
  import { restart, shutdown } from '../lib/powerdown.js'

  let error = $state('')
  async function run(fn) {
    error = ''
    try { await fn() } catch (e) { error = e.message }
  }
</script>

<section class="card stack">
  <h2>Restart or shut down</h2>
  {#if error}<div class="banner error">{error}</div>{/if}
  <p class="muted small">Shut down before unplugging the music box, so the SD card isn't damaged.</p>
  <div class="row">
    <button class="grow" onclick={() => run(restart)}>Restart</button>
    <button class="grow danger" onclick={() => run(shutdown)}>Shut down</button>
  </div>
</section>
