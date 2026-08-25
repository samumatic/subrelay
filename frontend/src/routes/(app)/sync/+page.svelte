<script>
  export let data;
  const preview = data.preview ?? { hasHistory: false, additions: 0, updates: 0, removals: 0 };
  const runs = data.runs ?? [];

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
    <button class="btn primary">Start sync</button>
    <button class="btn ghost">Schedule</button>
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
    <span>Policies</span>
    <h3>Conflict resolution</h3>
    <p>Choose how SubRelay resolves conflicting subscriptions.</p>
    <div class="list">
      <div class="list-item">
        <div class="list-item__meta">
          <strong>Merge strategy</strong>
          <small>Prefer canonical list, preserve new sources.</small>
        </div>
        <span class="badge success">Default</span>
      </div>
      <div class="list-item">
        <div class="list-item__meta">
          <strong>Audit every change</strong>
          <small>Review adds/removes before pushing.</small>
        </div>
        <span class="badge secondary">Optional</span>
      </div>
    </div>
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
