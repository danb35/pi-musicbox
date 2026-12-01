<script>
  // A clickable column heading that sorts by its field: once for ascending,
  // again for descending. `sort` is {key, dir}; onsort gets the field.
  let { col, sort, onsort } = $props()
  const active = $derived(sort.key === col.key)
</script>

<button
  class="sorthead"
  class:num={col.num}
  class:active
  onclick={() => onsort(col.key)}
  aria-label={`Sort by ${col.label}${active ? (sort.dir > 0 ? ', ascending' : ', descending') : ''}`}
>
  {col.label}<span class="arrow" aria-hidden="true">{active ? (sort.dir > 0 ? '▲' : '▼') : ''}</span>
</button>

<style>
  .sorthead {
    border: none;
    background: none;
    padding: 0;
    min-height: 0;
    font: inherit;
    font-weight: 600;
    color: var(--muted);
    cursor: pointer;
    text-align: left;
    white-space: nowrap;
    justify-self: start;
    justify-content: flex-start;
  }
  .sorthead.num { text-align: right; justify-self: end; justify-content: flex-end; }
  .sorthead:hover, .sorthead.active { color: var(--text); }
  .arrow { display: inline-block; width: 1.2em; font-size: 0.7em; padding-left: 2px; }
</style>
