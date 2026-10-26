<script>
  import { env as publicEnv } from '$env/dynamic/public';
  import { page } from '$app/stores';
  import { authClient } from '$lib/auth-client';
  import { goto } from '$app/navigation';
  import { browser } from '$app/environment';
  import { onMount } from 'svelte';

  export let data;

  const session = authClient.useSession();
  const appName = publicEnv.PUBLIC_APP_NAME || 'SubRelay';
  const appLicense = publicEnv.PUBLIC_APP_LICENSE || 'AGPL-3.0';
  const currentYear = new Date().getFullYear();
  let isUserMenuOpen = false;
  let userMenuElement;

  // Channels only calls admin-only relay routes (/api/subscriptions*).
  const allNavItems = [
    { href: '/', label: 'Overview' },
    { href: '/subscriptions', label: 'Channels', adminOnly: true },
    { href: '/connectors', label: 'Integrations' },
    { href: '/imports', label: 'Imports' },
    { href: '/sync', label: 'Sync Jobs' }
  ];
  $: navItems = allNavItems.filter((item) => !item.adminOnly || data?.isAdmin);

  const signOut = async () => {
    isUserMenuOpen = false;
    await authClient.signOut();
    await goto('/login');
  };

  const toggleUserMenu = () => {
    isUserMenuOpen = !isUserMenuOpen;
  };

  const closeUserMenu = () => {
    isUserMenuOpen = false;
  };

  $: serverUser = data?.user;
  $: user = $session?.data?.user ?? serverUser;
  $: displayName = user?.name || user?.email || 'Operator';
  $: initials = displayName.slice(0, 1).toUpperCase();
  $: newPipeEnabled =
    Boolean(data?.integrationAvailability?.newpipe) &&
    Boolean(data?.connectorSettings?.newpipe?.enabled);
  $: isCompanion = $page.url.pathname.startsWith('/companion');

  const shouldForceCompanion = () => {
    if (!newPipeEnabled) return false;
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

    const handleDocumentClick = (event) => {
      if (!isUserMenuOpen) return;
      if (userMenuElement && !userMenuElement.contains(event.target)) {
        isUserMenuOpen = false;
      }
    };

    const handleEscape = (event) => {
      if (event.key === 'Escape') {
        isUserMenuOpen = false;
      }
    };

    document.addEventListener('pointerdown', handleDocumentClick);
    document.addEventListener('keydown', handleEscape);
    return () => {
      document.removeEventListener('pointerdown', handleDocumentClick);
      document.removeEventListener('keydown', handleEscape);
    };
  });
</script>

{#if isCompanion}
  <div class="companion-shell">
    <header class="companion-header">
      <div class="sidebar__brand">SubRelay</div>
      <div class="topbar__actions">
        <div class="user-menu" bind:this={userMenuElement}>
          <button
            type="button"
            class="user-chip user-chip--button"
            on:click={toggleUserMenu}
            aria-haspopup="menu"
            aria-expanded={isUserMenuOpen}
          >
            <div class="user-chip__avatar">{initials}</div>
            <div class="user-chip__label">{displayName}</div>
            <span class="user-chip__chevron" aria-hidden="true">{isUserMenuOpen ? '▴' : '▾'}</span>
          </button>
          {#if isUserMenuOpen}
            <div class="user-menu__dropdown" role="menu">
              <a class="user-menu__item" href="/settings" role="menuitem" on:click={closeUserMenu}>Settings</a>
              {#if newPipeEnabled}
                <a class="user-menu__item" href="/companion" role="menuitem" on:click={closeUserMenu}>
                  Mobile upload
                </a>
              {/if}
              <button type="button" class="user-menu__item user-menu__button" role="menuitem" on:click={signOut}>
                Sign out
              </button>
            </div>
          {/if}
        </div>
      </div>
    </header>
    <main class="companion-content">
      <slot />
      <div class="companion-footer">
        <a class="btn ghost" href="/?full=1">Open full dashboard</a>
      </div>
      <footer class="app-footer app-footer--companion">
        <div class="app-footer__brand">
          <span class="app-footer__mark" aria-hidden="true">&copy;</span>
          <span>{appName}</span>
        </div>
        <span class="app-footer__meta">{currentYear} · {appLicense}</span>
      </footer>
    </main>
  </div>
{:else}
  <div class="app-shell">
    <header class="app-topbar">
      <div class="topbar__brand sidebar__brand">SubRelay</div>
      <div class="topbar__actions">
        <div class="user-menu" bind:this={userMenuElement}>
          <button
            type="button"
            class="user-chip user-chip--button"
            on:click={toggleUserMenu}
            aria-haspopup="menu"
            aria-expanded={isUserMenuOpen}
          >
            <div class="user-chip__avatar">{initials}</div>
            <div class="user-chip__label">{displayName}</div>
            <span class="user-chip__chevron" aria-hidden="true">{isUserMenuOpen ? '▴' : '▾'}</span>
          </button>
          {#if isUserMenuOpen}
            <div class="user-menu__dropdown" role="menu">
              <a class="user-menu__item" href="/settings" role="menuitem" on:click={closeUserMenu}>Settings</a>
              {#if newPipeEnabled}
                <a class="user-menu__item" href="/companion" role="menuitem" on:click={closeUserMenu}>
                  Mobile upload
                </a>
              {/if}
              <button type="button" class="user-menu__item user-menu__button" role="menuitem" on:click={signOut}>
                Sign out
              </button>
            </div>
          {/if}
        </div>
      </div>
    </header>

    <aside class="sidebar">
      <nav class="sidebar__nav">
        {#each navItems as item}
          <a class={`nav-link ${$page.url.pathname === item.href ? 'active' : ''}`} href={item.href}>
            {item.label}
          </a>
        {/each}
      </nav>
    </aside>

    <div class="app-main">
      <main class="content">
        <slot />
      </main>
      <footer class="app-footer">
        <div class="app-footer__brand">
          <span class="app-footer__mark" aria-hidden="true">&copy;</span>
          <span>{appName}</span>
        </div>
        <span class="app-footer__meta">{currentYear} · {appLicense}</span>
      </footer>
    </div>
  </div>
{/if}
