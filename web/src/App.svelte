<script>
  import { onMount } from 'svelte'
  import { live, connect } from './lib/live.svelte.js'
  import { route } from './lib/router.svelte.js'
  import Home from './pages/Home.svelte'
  import Music from './pages/Music.svelte'
  import Playlists from './pages/Playlists.svelte'
  import Schedules from './pages/Schedules.svelte'
  import Settings from './pages/Settings.svelte'
  import Power from './pages/Power.svelte'
  import GoingDown from './pages/GoingDown.svelte'
  import AskDialog from './lib/AskDialog.svelte'
  import PinDialog from './lib/PinDialog.svelte'
  import { refreshAuth } from './lib/auth.svelte.js'
  import { screen } from './lib/songs.svelte.js'

  const tabs = [
    { id: 'home', label: 'Home', icon: 'M3 11l9-8 9 8v10a1 1 0 0 1-1 1h-5v-7H9v7H4a1 1 0 0 1-1-1z' },
    { id: 'music', label: 'Music', icon: 'M9 18a3 3 0 1 1-2-2.83V5l12-2v12a3 3 0 1 1-2-2.83V7.4l-8 1.33z' },
    { id: 'playlists', label: 'Playlists', icon: 'M3 6h13M3 11h13M3 16h8M17 14v7m0 0l-3-3m3 3l3-3' },
    { id: 'schedules', label: 'Schedules', icon: 'M12 7v5l3 2M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0z' },
    { id: 'settings', label: 'Settings', icon: 'M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6zM19.4 13a7.6 7.6 0 0 0 0-2l2-1.6-2-3.4-2.4 1a7.4 7.4 0 0 0-1.7-1L15 3h-4l-.3 2.6a7.4 7.4 0 0 0-1.7 1l-2.4-1-2 3.4L6.6 11a7.6 7.6 0 0 0 0 2l-2 1.6 2 3.4 2.4-1a7.4 7.4 0 0 0 1.7 1L11 21h4l.3-2.6a7.4 7.4 0 0 0 1.7-1l2.4 1 2-3.4z' },
  ]
  const pages = { home: Home, music: Music, playlists: Playlists, schedules: Schedules, settings: Settings, power: Power }
  const Page = $derived(pages[route.page] || Home)

  onMount(() => { connect(); refreshAuth() })
</script>

<header>
  <a class="brand" href="#/home">Music Box</a>
  {#if !live.connected && !live.status?.going_down}
    <span class="chip warn">Reconnecting…</span>
  {/if}
</header>

<!-- The song tables on Music and Playlists use more width on a desktop. -->
<main class:wide={screen.wide && (route.page === 'music' || route.page === 'playlists')}>
  {#if live.status?.going_down}
    <GoingDown what={live.status.going_down} />
  {:else}
    <Page arg={route.arg} />
  {/if}
</main>

{#if !live.status?.going_down}
<nav>
  {#each tabs as t}
    <a href={'#/' + t.id} class:active={route.page === t.id || (route.page === 'power' && t.id === 'settings') || (!pages[route.page] && t.id === 'home')} aria-label={t.label}>
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d={t.icon} /></svg>
      <span>{t.label}</span>
    </a>
  {/each}
</nav>
{/if}

<AskDialog />
<PinDialog />

<style>
  header {
    position: sticky;
    top: 0;
    z-index: 5;
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: calc(env(safe-area-inset-top) + 10px) 16px 10px;
    background: var(--bg);
    border-bottom: 1px solid var(--line);
  }
  .brand { font-weight: 700; font-size: 1.15rem; color: var(--text); text-decoration: none; }
  main {
    max-width: 680px;
    margin: 0 auto;
    padding: 16px 16px calc(96px + env(safe-area-inset-bottom));
  }
  main.wide { max-width: 1040px; }
  nav {
    position: fixed;
    left: 0;
    right: 0;
    bottom: 0;
    z-index: 5;
    display: grid;
    grid-template-columns: repeat(5, 1fr);
    background: var(--card);
    border-top: 1px solid var(--line);
    padding-bottom: env(safe-area-inset-bottom);
  }
  nav a {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 2px;
    padding: 8px 0 6px;
    color: var(--muted);
    text-decoration: none;
    font-size: 0.75rem;
    min-height: 58px;
  }
  nav a.active { color: var(--accent); font-weight: 600; }
  nav svg { width: 24px; height: 24px; fill: none; stroke: currentColor; stroke-width: 1.8; stroke-linecap: round; stroke-linejoin: round; }
</style>
