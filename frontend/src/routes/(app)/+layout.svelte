<script>
  import ThemeToggle from '$lib/components/ThemeToggle.svelte';
  import { page } from '$app/stores';
  import { authClient } from '$lib/auth-client';
  import { goto } from '$app/navigation';

  export let data;

  const session = authClient.useSession();

  const navItems = [
    { href: '/', label: 'Dashboard', badge: 'Core' },
    { href: '/connectors', label: 'Connectors', badge: 'Sync' },
    { href: '/imports', label: 'Imports', badge: 'Ingest' },
    { href: '/sync', label: 'Sync Runs', badge: 'Live' }
  ];

  const signOut = async () => {
    await authClient.signOut();
    await goto('/login');
  };

  $: serverUser = data?.user;
  $: user = $session?.data?.user ?? serverUser;
  $: displayName = user?.name || user?.email || 'Operator';
  $: initials = displayName.slice(0, 1).toUpperCase();
</script>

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
