<script>
  // A list reordered by dragging a handle (⠿). Pointer events, so it works
  // with touch as well as a mouse; the arrow keys move a focused handle.
  // `items` is bound and reordered in place; the row snippet renders each.
  let { items = $bindable(), row, key = (x, i) => x + '#' + i, label = 'item' } = $props()

  let listEl = $state()
  let drag = $state(null) // {from, to, dy}
  let rects = []
  let startY = 0

  function pageY(e) { return e.clientY + window.scrollY }

  function down(e, i) {
    if (e.button !== undefined && e.button !== 0) return
    e.preventDefault()
    e.currentTarget.setPointerCapture(e.pointerId)
    rects = [...listEl.children].map((el) => {
      const r = el.getBoundingClientRect()
      return { top: r.top + window.scrollY, h: r.height }
    })
    startY = pageY(e)
    drag = { from: i, to: i, dy: 0 }
  }

  function move(e) {
    if (!drag) return
    // Scroll when dragging near the top or bottom of the screen.
    const edge = 70
    if (e.clientY < edge) window.scrollBy(0, -10)
    else if (e.clientY > window.innerHeight - edge) window.scrollBy(0, 10)
    drag.dy = pageY(e) - startY
    const mid = rects[drag.from].top + rects[drag.from].h / 2 + drag.dy
    let to = 0
    for (let j = 0; j < rects.length; j++) if (mid > rects[j].top + rects[j].h / 2) to = j
    if (mid < rects[0].top + rects[0].h / 2) to = 0
    drag.to = to
  }

  function up() {
    if (!drag) return
    const { from, to } = drag
    if (from !== to) {
      const [x] = items.splice(from, 1)
      items.splice(to, 0, x)
    }
    drag = null
  }

  // How far row j shifts to make room for the dragged one.
  function shift(j) {
    if (!drag || j === drag.from) return 0
    const h = rects[drag.from]?.h ?? 0
    if (drag.from < j && j <= drag.to) return -h
    if (drag.to <= j && j < drag.from) return h
    return 0
  }

  function key_(e, i) {
    const j = e.key === 'ArrowUp' ? i - 1 : e.key === 'ArrowDown' ? i + 1 : -1
    if (j < 0 || j >= items.length) return
    e.preventDefault()
    const [x] = items.splice(i, 1)
    items.splice(j, 0, x)
    // Keep focus on the moved row's handle.
    queueMicrotask(() => listEl.children[j]?.querySelector('.handle')?.focus())
  }
</script>

<ol class="list sortable" bind:this={listEl} class:dragging={drag}>
  {#each items as item, i (key(item, i))}
    <li
      class:lifted={drag?.from === i}
      style:transform={drag ? `translateY(${drag.from === i ? drag.dy : shift(i)}px)` : ''}
    >
      <button
        class="handle"
        aria-label={`Drag to reorder ${label} ${i + 1}; or use the arrow keys`}
        onpointerdown={(e) => down(e, i)}
        onpointermove={move}
        onpointerup={up}
        onpointercancel={up}
        onkeydown={(e) => key_(e, i)}
      >⠿</button>
      {@render row(item, i)}
    </li>
  {/each}
</ol>

<style>
  .sortable li { background: var(--card); position: relative; }
  .sortable.dragging li { transition: transform 120ms ease; }
  .sortable.dragging li.lifted {
    transition: none;
    z-index: 2;
    box-shadow: 0 6px 20px rgb(0 0 0 / 0.25);
    border-radius: 8px;
  }
  .handle {
    touch-action: none;
    cursor: grab;
    border: none;
    background: none;
    color: var(--muted);
    font-size: 1.3rem;
    width: 40px;
    min-height: var(--tap);
    padding: 0;
  }
  .dragging .handle { cursor: grabbing; }
</style>
