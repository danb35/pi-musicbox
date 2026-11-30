<script>
  import { dialog, answer } from './ask.svelte.js'

  let okButton = $state()
  $effect(() => { if (dialog.open) okButton?.focus() })
  function onKey(e) { if (dialog.open && e.key === 'Escape') answer(false) }
</script>

<svelte:window onkeydown={onKey} />

{#if dialog.open}
  <div class="backdrop" onclick={() => answer(false)} role="presentation"></div>
  <div class="box" role="alertdialog" aria-modal="true" aria-labelledby="ask-msg">
    <p id="ask-msg">{dialog.message}</p>
    <div class="row">
      <button class="grow" class:primary={!dialog.danger} class:danger-fill={dialog.danger} bind:this={okButton} onclick={() => answer(true)}>{dialog.ok}</button>
      <button class="grow" onclick={() => answer(false)}>Cancel</button>
    </div>
  </div>
{/if}

<style>
  .backdrop { position: fixed; inset: 0; background: rgb(0 0 0 / 0.45); z-index: 20; }
  .box {
    position: fixed;
    z-index: 21;
    left: 16px;
    right: 16px;
    top: 50%;
    transform: translateY(-50%);
    max-width: 480px;
    margin: 0 auto;
    background: var(--card);
    border: 1px solid var(--line);
    border-radius: var(--radius);
    padding: 18px;
    box-shadow: 0 10px 40px rgb(0 0 0 / 0.3);
  }
  .box p { white-space: pre-line; margin-bottom: 16px; }
  .danger-fill { background: var(--danger); color: #fff; border-color: var(--danger); }
</style>
