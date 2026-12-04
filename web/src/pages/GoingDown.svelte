<script>
  // Replaces every page once the music box is restarting or shutting down.
  // A fresh status from the live stream, after it's back, clears it.
  let { what } = $props()
</script>

<section class="card stack" role="status">
  {#if what === 'shutdown'}
    <h1>Shutting down</h1>
    <p>Don't unplug it yet. The green light on the Raspberry Pi flashes slowly several times, comes on for a second, then goes out. Once it has, it's safe to unplug. If you can't see the light, wait a minute.</p>
    <p class="muted">To turn the music box back on, unplug it and plug it back in. This page reconnects by itself, usually within two minutes. If it doesn't, reload it.</p>
  {:else}
    <h1>Restarting</h1>
    <p>The music box is back in a minute or two. This page reconnects by itself. If it doesn't, reload it.</p>
  {/if}
</section>
