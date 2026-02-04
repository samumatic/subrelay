<script>
  import ThemeToggle from '$lib/components/ThemeToggle.svelte';
</script>

<div class="auth-shell">
  <div class="auth-card">
    <div class="auth-header">
      <div class="sidebar__brand">SubRelay</div>
      <ThemeToggle />
    </div>
    <slot />
  </div>
</div>
