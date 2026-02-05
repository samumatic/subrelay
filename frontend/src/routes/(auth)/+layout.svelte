<script>
  import { env as publicEnv } from '$env/dynamic/public';
  import ThemeToggle from '$lib/components/ThemeToggle.svelte';

  const appName = publicEnv.PUBLIC_APP_NAME || 'SubRelay';
  const appLicense = publicEnv.PUBLIC_APP_LICENSE || 'AGPL-3.0';
  const currentYear = new Date().getFullYear();
</script>

<div class="auth-shell">
  <div class="auth-card">
    <div class="auth-header">
      <div class="sidebar__brand">SubRelay</div>
      <ThemeToggle />
    </div>
    <slot />
    <footer class="app-footer app-footer--auth">
      <div class="app-footer__brand">
        <span class="app-footer__mark" aria-hidden="true">&copy;</span>
        <span>{appName}</span>
      </div>
      <span class="app-footer__meta">{currentYear} · {appLicense}</span>
    </footer>
  </div>
</div>
