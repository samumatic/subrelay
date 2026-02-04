<script>
  import ThemeToggle from '$lib/components/ThemeToggle.svelte';
  import { page } from '$app/stores';
  import { authClient } from '$lib/auth-client';
  import { goto } from '$app/navigation';
  import { browser } from '$app/environment';
  import { onMount } from 'svelte';

  export let data;

  const session = authClient.useSession();

  const navItems = [
    { href: '/', label: 'Dashboard', badge: 'Core' },
    { href: '/account', label: 'Account', badge: 'Profile' },
    { href: '/subscriptions', label: 'Subscriptions', badge: 'Truth' },
    { href: '/connectors', label: 'Connectors', badge: 'Sync' },
    { href: '/imports', label: 'Imports', badge: 'Ingest' },
    { href: '/sync', label: 'Sync Runs', badge: 'Live' },
    { href: '/companion', label: 'Companion', badge: 'Mobile' },
    { href: '/admin', label: 'Admin', badge: 'Config' }
  ];

  const signOut = async () => {
    await authClient.signOut();
    await goto('/login');
  };

  $: serverUser = data?.user;
  $: user = $session?.data?.user ?? serverUser;
  $: displayName = user?.name || user?.email || 'Operator';
  $: initials = displayName.slice(0, 1).toUpperCase();
  $: isCompanion = $page.url.pathname.startsWith('/companion');

  const shouldForceCompanion = () => {
    if (!browser) return false;
    if ($page.url.searchParams.get('full') === '1') {
      return false;
    }
    return window.matchMedia('(max-width: 900px)').matches;
  };

  onMount(() => {
    if (shouldForceCompanion() && !isCompanion) {
      goto('/companion');
    }
  });
</script>

{#if isCompanion}
  <div class="companion-shell">
    <header class="companion-header">
      <div class="sidebar__brand">SubRelay</div>
      <div class="topbar__actions">
        <ThemeToggle />
        <button type="button" class="btn muted" on:click={signOut}>Sign out</button>
      </div>
    </header>
    <main class="companion-content">
      <slot />
      <div class="companion-footer">
        <a class="btn ghost" href="/?full=1">Open full dashboard</a>
      </div>
    </main>
  </div>
{:else}
  <div class="app-shell">
    <aside class="sidebar">
      <div class="sidebar__brand">SubRelay</div>
      <nav class="sidebar__nav">
        {#each navItems as item}
          <a class={`nav-link ${$page.url.pathname === item.href ? 'active' : ''}`} href={item.href}>
            <span>{item.label}</span>
            <span class="nav-badge">{item.badge}</span>
          </a>
        {/each}
      </nav>
      <div class="pill">Sync workspace</div>
    </aside>

    <div class="app-main">
      <header class="topbar">
        <div class="topbar__title">
          <span>Subscription Control</span>
          <h2>Keep every frontend aligned.</h2>
        </div>
        <div class="topbar__actions">
          <ThemeToggle />
          <div class="user-chip">
            <div class="user-chip__avatar">{initials}</div>
            <div>{displayName}</div>
          </div>
          <button type="button" class="btn muted" on:click={signOut}>Sign out</button>
        </div>
      </header>

      <main class="content">
        <slot />
      </main>
    </div>
  </div>
{/if}
