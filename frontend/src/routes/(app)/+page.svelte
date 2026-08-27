<script>
  import { onMount } from 'svelte';
  import { browser } from '$app/environment';

  export let data;

  const WELCOME_DISMISS_KEY = 'subrelay-welcome-dismissed';
  let showWelcome = false;

  onMount(() => {
    try {
      showWelcome = localStorage.getItem(WELCOME_DISMISS_KEY) !== '1';
    } catch {
      showWelcome = true;
    }
  });

  const dismissWelcome = () => {
    showWelcome = false;
    if (!browser) return;
    try {
      localStorage.setItem(WELCOME_DISMISS_KEY, '1');
    } catch {
      // Private browsing or storage disabled - dismissal just won't persist.
    }
  };

  const connectors = data.connectors ?? [];
  const preview = data.preview ?? { hasHistory: false, additions: 0, updates: 0, removals: 0 };

  const plannedCount = connectors.filter((item) => item.status === 'planned').length;

  const configureHref = (connector) =>
    connector.id === 'youtube' || connector.id === 'freetube' ? '/imports' : '/connectors';

  const tubeshelf = data.tubeshelf ?? { enabled: false, endpoint: '' };
  const tubeshelfConfigured = tubeshelf.enabled && (tubeshelf.endpoint || '').trim().length > 0;
  const totalSubscriptions = preview.totalCount ?? 0;

  const relayNotes = [
    totalSubscriptions === 0 && {
      title: 'Add your first channels',
      detail: 'Import an export or add channels manually to start syncing.',
      href: '/imports',
      badge: 'Required'
    },
    data.tubeshelfAvailable &&
      !tubeshelfConfigured && {
        title: 'Configure TubeShelf',
        detail: 'Enable it and set your endpoint to unlock automatic sync.',
        href: '/connectors',
        badge: 'Optional'
      },
    !data.hasActiveApiKey && {
      title: 'Generate an API key',
      detail: 'Needed for external apps to sync with SubRelay.',
      href: '/settings',
      badge: 'Optional'
    }
  ].filter(Boolean);

  const displayName = data.user?.name?.trim() || data.user?.email || 'there';

  const gettingStartedSteps = [
    {
      title: 'Import your subscriptions',
      detail: 'Upload a YouTube, FreeTube, NewPipe, or Invidious export.',
      href: '/imports',
      done: totalSubscriptions > 0
    },
    {
      title: 'Connect a sync source',
      detail: 'Enable TubeShelf or Invidious to keep pulling automatically.',
      href: '/connectors',
      done: tubeshelfConfigured
    },
    {
      title: 'Generate an API key',
      detail: 'Let other apps read and write your subscriptions.',
      href: '/settings',
      done: data.hasActiveApiKey ?? false
    }
  ];

  const formatAsOf = (iso) => {
    if (!iso) return '';
    const diffMs = Date.now() - new Date(iso).getTime();
    const minutes = Math.round(diffMs / 60000);
    if (minutes < 1) return 'moments ago';
    if (minutes < 60) return `${minutes}m ago`;
    const hours = Math.round(minutes / 60);
    if (hours < 24) return `${hours}h ago`;
    return `${Math.round(hours / 24)}d ago`;
  };
</script>

{#if showWelcome}
  <div class="card welcome-card">
    <button
      type="button"
      class="welcome-card__dismiss"
      aria-label="Dismiss welcome message"
      on:click={dismissWelcome}
    >
      &times;
    </button>
    <span class="badge secondary">Welcome</span>
    <h2>Hi {displayName}, welcome to SubRelay</h2>
    <p class="helper">
      SubRelay keeps your YouTube subscriptions in sync across FreeTube, NewPipe, Invidious,
      TubeShelf, and more &mdash; one canonical list, synced everywhere. Here's how to get started.
    </p>
    <div class="welcome-steps">
      {#each gettingStartedSteps as step, index}
        <a class="welcome-step" class:is-done={step.done} href={step.href}>
          <span class="welcome-step__index">{step.done ? '✓' : index + 1}</span>
          <span class="welcome-step__body">
            <strong>{step.title}</strong>
            <small>{step.detail}</small>
          </span>
        </a>
      {/each}
    </div>
  </div>
{/if}

<div class="section-header">
  <div>
    <h1>Dashboard</h1>
    <p>Monitor sync health, connectors, and upcoming actions.</p>
  </div>
  <div class="section-actions">
    <a class="btn primary" href="/sync">Run sync</a>
    <a class="btn ghost" href="/imports">Import YouTube</a>
  </div>
</div>

<div class="grid-3">
  <div class="card">
    <span>Connectors</span>
    <h3>{connectors.length}</h3>
    <p class="helper">Frontends connected to your relay.</p>
  </div>
  <div class="card">
    <span>Status</span>
    <h3>{plannedCount} planned</h3>
    <p class="helper">Adapters are staged and ready for setup.</p>
  </div>
  <div class="card">
    <span>Next Sync</span>
    <h3>On demand</h3>
    <p class="helper">Trigger sync runs from the sync panel.</p>
  </div>
</div>

<div class="grid-2">
  <div class="card">
    <div class="section-header">
      <div>
        <h2>Last Sync Change</h2>
        <p>
          {#if preview.hasHistory && preview.asOf}
            What the most recent sync changed, {formatAsOf(preview.asOf)}.
          {:else}
            No subscription changes recorded yet.
          {/if}
        </p>
      </div>
      <span class="badge">{preview.hasHistory ? 'Recorded' : 'None yet'}</span>
    </div>
    <div class="grid-3">
      <div class="stat">
        <span>Additions</span>
        <strong>{preview.additions ?? 0}</strong>
      </div>
      <div class="stat">
        <span>Updates</span>
        <strong>{preview.updates ?? 0}</strong>
      </div>
      <div class="stat">
        <span>Removals</span>
        <strong>{preview.removals ?? 0}</strong>
      </div>
    </div>
  </div>

  <div class="card">
    <div class="section-header">
      <div>
        <h2>Relay Notes</h2>
        <p>Setup tasks based on your account's current state.</p>
      </div>
    </div>
    <div class="list">
      {#if relayNotes.length === 0}
        <div class="list-item">
          <div class="list-item__meta">
            <strong>You're all set.</strong>
            <small>No pending setup tasks right now.</small>
          </div>
          <span class="badge success">Done</span>
        </div>
      {:else}
        {#each relayNotes as note}
          <a class="list-item list-item--link" href={note.href}>
            <div class="list-item__meta">
              <strong>{note.title}</strong>
              <small>{note.detail}</small>
            </div>
            <span class={`badge ${note.badge === 'Required' ? 'secondary' : ''}`}>{note.badge}</span>
          </a>
        {/each}
      {/if}
    </div>
  </div>
</div>

<div class="card">
  <div class="section-header">
    <div>
      <h2>Connector Health</h2>
      <p>Snapshot of each connector in the relay mesh.</p>
    </div>
  </div>
  <div class="table">
    {#if connectors.length === 0}
      <div class="list-item">
        <div class="list-item__meta">
          <strong>No connectors registered yet.</strong>
          <small>Add your first source to unlock sync runs.</small>
        </div>
        <span class="badge">Empty</span>
      </div>
    {:else}
      {#each connectors as connector}
        <div class="table-row">
          <div class="list-item__meta">
            <strong>{connector.name}</strong>
            <small>{connector.category}</small>
          </div>
          <div>
            <span class="pill">{connector.capabilities?.join(' · ')}</span>
          </div>
          <div>
            <span class="badge secondary">{connector.status}</span>
          </div>
          <a class="btn ghost" href={configureHref(connector)}>Configure</a>
        </div>
      {/each}
    {/if}
  </div>
</div>

<style>
  .welcome-card {
    position: relative;
    gap: 16px;
  }

  .welcome-card__dismiss {
    position: absolute;
    top: 16px;
    right: 16px;
    width: 28px;
    height: 28px;
    display: flex;
    align-items: center;
    justify-content: center;
    border: 1px solid var(--border);
    border-radius: 999px;
    background: var(--surface-2);
    color: var(--text);
    font-size: 1rem;
    line-height: 1;
    cursor: pointer;
  }

  .welcome-card__dismiss:hover {
    background: var(--surface-3);
  }

  .welcome-steps {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: 12px;
  }

  .welcome-step {
    display: flex;
    align-items: flex-start;
    gap: 12px;
    padding: 14px 16px;
    border-radius: 16px;
    background: var(--surface-2);
    border: 1px solid var(--border);
  }

  .welcome-step__index {
    flex-shrink: 0;
    width: 26px;
    height: 26px;
    display: flex;
    align-items: center;
    justify-content: center;
    border-radius: 999px;
    background: var(--surface-3);
    font-size: 0.85rem;
    font-weight: 600;
  }

  .welcome-step.is-done .welcome-step__index {
    background: var(--accent-3);
    color: var(--surface);
  }

  .welcome-step__body {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }

  @media (max-width: 860px) {
    .welcome-steps {
      grid-template-columns: 1fr;
    }
  }
</style>
