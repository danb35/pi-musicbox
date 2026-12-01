<script>
  // Progress rows for an uploader from uploads.svelte.js.
  let { uploader } = $props()
</script>

{#if uploader.items.length}
  <ul class="list uploads">
    {#each uploader.items as item}
      <li>
        <div class="grow">
          <div class="ellipsis">{item.name}</div>
          {#if item.status === 'uploading' || item.status === 'waiting'}
            <progress max="1" value={item.progress}></progress>
          {:else if item.status === 'error'}
            <div class="small err">{item.message}</div>
          {:else}
            <div class="small muted">Added{item.message ? ` (${item.message})` : ''}</div>
          {/if}
        </div>
        <span class="small">{item.status === 'done' ? '✓' : item.status === 'error' ? '✕' : Math.round(item.progress * 100) + '%'}</span>
      </li>
    {/each}
  </ul>
  {#if !uploader.busy}
    <button class="small" onclick={() => uploader.clearDone()}>Clear list</button>
  {/if}
{/if}

<style>
  .uploads { text-align: left; margin-top: 8px; }
  progress { width: 100%; accent-color: var(--accent); }
  .err { color: var(--danger); }
</style>
