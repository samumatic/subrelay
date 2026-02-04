<script>
  import '../app.css';
  import { onMount } from 'svelte';

  const applyTheme = (value) => {
    document.documentElement.dataset.theme = value;
  };

  onMount(() => {
    const saved = localStorage.getItem('theme');
    if (saved === 'light' || saved === 'dark') {
      applyTheme(saved);
      return;
    }

    const prefersDark = window.matchMedia('(prefers-color-scheme: dark)').matches;
    applyTheme(prefersDark ? 'dark' : 'light');
  });
</script>

<slot />
