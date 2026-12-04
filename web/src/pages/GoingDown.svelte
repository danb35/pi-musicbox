<script>
  // Replaces every page once the music box is restarting or shutting down.
  // A fresh status from the live stream, after it's back, clears it.
  let { what } = $props()
</script>

<section class="card stack" role="status">
  {#if what === 'shutdown'}
    <h1>Shutting down</h1>
    <p>Wait until the green light on the Raspberry Pi goes out and stays out before you unplug it. If you can't see the light, wait a minute.</p>
    <p class="muted">To turn the music box back on, unplug it and plug it back in. This page reconnects by itself.</p>
  {:else}
    <h1>Restarting</h1>
    <p>The music box is back in about a minute. This page reconnects by itself.</p>
  {/if}
</section>
