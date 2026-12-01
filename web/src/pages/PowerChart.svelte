<script>
  // One-series line chart of battery charge (or voltage while the charge
  // is still being estimated) over the last days, with a hover crosshair.
  // No legend: the title names the series.
  import { zone } from '../lib/format.js'

  let { points = [], metric = 'soc', tz: rawTz, refs = [] } = $props()
  const tz = $derived(zone(rawTz))

  let width = $state(600)
  const H = 220, PAD = { l: 40, r: 12, t: 12, b: 28 }
  const GAP = 25 * 60 * 1000 // break the line across gaps (device off)

  const val = (p) => (metric === 'soc' ? p.soc : p.v)
  const data = $derived(points.filter((p) => val(p) != null).map((p) => ({ t: new Date(p.t).getTime(), y: val(p) })))

  const x0 = $derived(data.length ? data[0].t : 0)
  const x1 = $derived(data.length ? data[data.length - 1].t : 1)
  const [y0, y1] = $derived.by(() => {
    if (metric === 'soc') return [0, 100]
    const ys = data.map((d) => d.y)
    const lo = Math.min(...ys), hi = Math.max(...ys)
    return [Math.floor((lo - 0.2) * 5) / 5, Math.ceil((hi + 0.2) * 5) / 5]
  })
  const sx = (t) => PAD.l + ((t - x0) / Math.max(1, x1 - x0)) * (width - PAD.l - PAD.r)
  const sy = (y) => PAD.t + (1 - (y - y0) / Math.max(1e-9, y1 - y0)) * (H - PAD.t - PAD.b)

  const path = $derived.by(() => {
    let d = '', prev = null
    for (const p of data) {
      d += `${prev && p.t - prev.t <= GAP ? 'L' : 'M'}${sx(p.t).toFixed(1)},${sy(p.y).toFixed(1)}`
      prev = p
    }
    return d
  })

  const yTicks = $derived(metric === 'soc' ? [0, 50, 100] : [y0, (y0 + y1) / 2, y1])
  const dayTicks = $derived.by(() => {
    const out = []
    if (!data.length) return out
    const fmt = new Intl.DateTimeFormat([], { timeZone: tz, weekday: 'short' })
    const hourOf = (t) => Number(new Intl.DateTimeFormat('en-GB', { timeZone: tz, hour: 'numeric', hourCycle: 'h23' }).format(t))
    for (let t = Math.ceil(x0 / 3.6e6) * 3.6e6; t <= x1; t += 3.6e6) {
      if (hourOf(t) === 0) out.push({ t, label: fmt.format(t) })
    }
    return out
  })

  const fmtY = (y) => (metric === 'soc' ? `${Math.round(y)}%` : `${y.toFixed(1)} V`)
  const fmtWhen = (t) => new Date(t).toLocaleString([], { timeZone: tz, weekday: 'short', hour: 'numeric', minute: '2-digit' })

  let hover = $state(null)
  function onMove(e) {
    if (!data.length) return
    const r = e.currentTarget.getBoundingClientRect()
    const px = ((e.clientX - r.left) / r.width) * width
    const t = x0 + ((px - PAD.l) / (width - PAD.l - PAD.r)) * (x1 - x0)
    let best = data[0]
    for (const d of data) if (Math.abs(d.t - t) < Math.abs(best.t - t)) best = d
    hover = best
  }
</script>

<div class="chart" bind:clientWidth={width}>
  {#if data.length < 2}
    <p class="muted small empty">Not enough history yet. It fills in as the music box runs.</p>
  {:else}
    <svg viewBox={`0 0 ${width} ${H}`} width={width} height={H} role="img"
      aria-label={metric === 'soc' ? 'Battery charge over time' : 'Battery voltage over time'}
      onpointermove={onMove} onpointerleave={() => (hover = null)}>
      {#each yTicks as y}
        <line class="grid" x1={PAD.l} x2={width - PAD.r} y1={sy(y)} y2={sy(y)} />
        <text class="axis" x={PAD.l - 6} y={sy(y) + 4} text-anchor="end">{fmtY(y)}</text>
      {/each}
      {#each refs as r}
        {#if r.y > y0 && r.y < y1}
          <line class="ref" x1={PAD.l} x2={width - PAD.r} y1={sy(r.y)} y2={sy(r.y)} />
          <text class="axis" x={width - PAD.r} y={sy(r.y) - 4} text-anchor="end">{r.label}</text>
        {/if}
      {/each}
      {#each dayTicks as d}
        <line class="grid" x1={sx(d.t)} x2={sx(d.t)} y1={PAD.t} y2={H - PAD.b} />
        <text class="axis" x={sx(d.t) + 4} y={H - 8}>{d.label}</text>
      {/each}
      <path class="line" d={path} />
      {#if hover}
        <line class="cross" x1={sx(hover.t)} x2={sx(hover.t)} y1={PAD.t} y2={H - PAD.b} />
        <circle class="dot" cx={sx(hover.t)} cy={sy(hover.y)} r="5" />
      {/if}
    </svg>
    {#if hover}
      <div class="tip" style:left={`${Math.min(Math.max(sx(hover.t), 70), width - 70)}px`}>
        <strong>{fmtY(hover.y)}</strong> <span class="muted">{fmtWhen(hover.t)}</span>
      </div>
    {/if}
  {/if}
</div>

<style>
  .chart { position: relative; width: 100%; touch-action: pan-y; }
  svg { display: block; overflow: visible; }
  .grid { stroke: var(--line); stroke-width: 1; }
  .ref { stroke: var(--muted); stroke-width: 1; stroke-dasharray: 3 4; opacity: 0.7; }
  .axis { fill: var(--muted); font-size: 11px; }
  .line { fill: none; stroke: var(--accent); stroke-width: 2; stroke-linejoin: round; stroke-linecap: round; }
  .cross { stroke: var(--muted); stroke-width: 1; }
  .dot { fill: var(--accent); stroke: var(--card); stroke-width: 2; }
  .tip {
    position: absolute;
    top: 0;
    transform: translateX(-50%);
    background: var(--card);
    border: 1px solid var(--line);
    border-radius: 8px;
    padding: 4px 8px;
    font-size: 0.85rem;
    white-space: nowrap;
    pointer-events: none;
  }
  .empty { padding: 24px 0; text-align: center; }
</style>
