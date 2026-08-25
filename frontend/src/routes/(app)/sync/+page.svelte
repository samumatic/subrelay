<script>
  import { env as publicEnv } from '$env/dynamic/public';
  import { invalidateAll } from '$app/navigation';

  export let data;
  $: preview = data.preview ?? { hasHistory: false, additions: 0, updates: 0, removals: 0 };
  $: runs = data.runs ?? [];
  $: tubeshelf = data.tubeshelf ?? { enabled: false, endpoint: '' };
  $: scheduler = data.scheduler ?? null;
  $: autoMergeImports = data.autoMergeImports ?? false;

  const apiBase = publicEnv.PUBLIC_API_BASE_URL || '/relay';

  let syncRunning = false;
  let syncStatus = 'idle';
  let syncMessage = '';

  $: tubeshelfReady = tubeshelf.enabled && tubeshelf.endpoint.trim().length > 0;

  const startSync = async () => {
    if (!tubeshelfReady) {
      syncStatus = 'error';
      syncMessage = 'Enable TubeShelf with an endpoint in Connectors first - that\'s the only source SubRelay can sync without asking you for a token each time.';
      return;
    }

    syncRunning = true;
    syncStatus = 'idle';
    syncMessage = '';

    try {
      const res = await fetch(`${apiBase}/api/connectors/tubeshelf/pull`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ endpoint: tubeshelf.endpoint, replace: false })
      });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload?.message || payload?.error || 'Sync failed.');
      }
      syncStatus = 'success';
      syncMessage = `Pulled ${payload.remoteCount} subscriptions from TubeShelf. Canonical list now has ${payload.finalCount}.`;
      await invalidateAll();
    } catch (error) {
      syncStatus = 'error';
      syncMessage = error?.message || 'Sync failed.';
    } finally {
      syncRunning = false;
    }
  };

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

  const formatDeltaLabel = (delta) => {
    if (delta === null || delta === undefined) return 'Initial';
    if (delta > 0) return `+${delta}`;
    if (delta < 0) return `${delta}`;
    return 'No change';
  };

  const deltaBadgeClass = (delta) => {
    if (delta === null || delta === undefined) return 'badge secondary';
    if (delta > 0) return 'badge success';
    if (delta < 0) return 'badge danger';
    return 'badge';
  };
</script>

<div class="section-header">
  <div>
    <h1>Sync Runs</h1>
    <p>Trigger and monitor synchronization sessions.</p>
  </div>
  <div class="section-actions">
    <button class="btn primary" on:click={startSync} disabled={syncRunning}>
      {syncRunning ? 'Syncing…' : 'Start sync'}
    </button>
    <a class="btn ghost" href="/settings">Schedule</a>
  </div>
</div>

{#if syncMessage}
  <div class={`notice ${syncStatus === 'success' ? 'notice--success' : ''}`}>{syncMessage}</div>
{/if}

{#if scheduler?.enabled && scheduler.intervalMinutes}
  <p class="helper">
    Automatic TubeShelf sync runs every {scheduler.intervalMinutes}m for {scheduler.scheduledUserCount}
    configured user{scheduler.scheduledUserCount === 1 ? '' : 's'}. Change the interval in
    <a href="/settings">Settings</a>.
  </p>
{/if}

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
    <span>Policies</span>
    <h3>Conflict resolution</h3>
    <p>How SubRelay currently handles conflicting subscriptions.</p>
    <div class="list">
      <div class="list-item">
        <div class="list-item__meta">
          <strong>Merge strategy</strong>
          <small>Additive merge: keeps existing channels, adds new ones, never removes on its own.</small>
        </div>
        <span class="badge success">Always on</span>
      </div>
      <div class="list-item">
        <div class="list-item__meta">
          <strong>Auto-merge imports</strong>
          <small>
            {#if autoMergeImports}
              File imports (Imports page, API) apply immediately.
            {:else}
              File imports are held for review - you'll see the diff and choose to apply it.
            {/if}
          </small>
        </div>
        <span class={`badge ${autoMergeImports ? 'success' : 'secondary'}`}>
          {autoMergeImports ? 'On' : 'Off'}
        </span>
      </div>
    </div>
    <p class="helper">Change this in <a href="/settings">Settings</a>.</p>
  </div>
</div>

<div class="card">
  <div class="section-header">
    <div>
      <h2>Run History</h2>
      <p>Every recorded change to the canonical subscription list, most recent first.</p>
    </div>
  </div>
  <div class="list">
    {#if runs.length === 0}
      <div class="list-item">
        <div class="list-item__meta">
          <strong>No runs yet.</strong>
          <small>Trigger your first sync to populate history.</small>
        </div>
        <span class="badge">Empty</span>
      </div>
    {:else}
      {#each runs as run (run.id)}
        <div class="list-item">
          <div class="list-item__meta">
            <strong>{new Date(run.createdAt).toLocaleString()}</strong>
            <small>{run.subscriptionCount} subscription{run.subscriptionCount === 1 ? '' : 's'} total &middot; {formatAsOf(run.createdAt)}</small>
          </div>
          <span class={deltaBadgeClass(run.delta)}>{formatDeltaLabel(run.delta)}</span>
        </div>
      {/each}
    {/if}
  </div>
</div>
