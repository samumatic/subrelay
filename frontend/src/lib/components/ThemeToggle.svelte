<script>
  import { onMount } from 'svelte';

  let theme = 'light';

  const setTheme = (value) => {
    theme = value;
    document.documentElement.dataset.theme = value;
    localStorage.setItem('theme', value);
  };

  const toggleTheme = () => {
    setTheme(theme === 'dark' ? 'light' : 'dark');
  };

  onMount(() => {
    const saved = localStorage.getItem('theme');
    if (saved === 'light' || saved === 'dark') {
      setTheme(saved);
      return;
    }

    const prefersDark = window.matchMedia('(prefers-color-scheme: dark)').matches;
    setTheme(prefersDark ? 'dark' : 'light');
  });
</script>

<button type="button" class="theme-toggle" on:click={toggleTheme} aria-label="Toggle theme" aria-pressed={theme === 'dark'}>
  <span class="theme-toggle__text">{theme === 'dark' ? 'Dark' : 'Light'}</span>
  <span class="theme-toggle__icon" aria-hidden="true">
    {#if theme === 'dark'}
      <svg viewBox="0 0 24 24" role="img" focusable="false">
        <path
          d="M12 3a9 9 0 1 0 9 9A7 7 0 0 1 12 3z"
          fill="currentColor"
        />
      </svg>
    {:else}
      <svg viewBox="0 0 24 24" role="img" focusable="false">
        <circle cx="12" cy="12" r="5" fill="currentColor" />
        <g stroke="currentColor" stroke-width="1.6" stroke-linecap="round">
          <line x1="12" y1="2" x2="12" y2="5" />
          <line x1="12" y1="19" x2="12" y2="22" />
          <line x1="2" y1="12" x2="5" y2="12" />
          <line x1="19" y1="12" x2="22" y2="12" />
          <line x1="4.5" y1="4.5" x2="6.6" y2="6.6" />
          <line x1="17.4" y1="17.4" x2="19.5" y2="19.5" />
          <line x1="4.5" y1="19.5" x2="6.6" y2="17.4" />
          <line x1="17.4" y1="6.6" x2="19.5" y2="4.5" />
        </g>
      </svg>
    {/if}
  </span>
</button>
