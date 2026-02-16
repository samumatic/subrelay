<script>
  export let data;

  const connectors = data.connectors ?? [];
  const preview = data.preview ?? { additions: 0, updates: 0, removals: 0 };

  const plannedCount = connectors.filter((item) => item.status === 'planned').length;
</script>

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
        <h2>Sync Preview</h2>
        <p>Projected changes based on the latest connector scans.</p>
      </div>
      <span class="badge">Pending</span>
    </div>
    <div class="grid-3">
      <div class="stat">
        <span>Additions</span>
        <strong>{preview.additions}</strong>
      </div>
      <div class="stat">
        <span>Updates</span>
        <strong>{preview.updates}</strong>
      </div>
      <div class="stat">
        <span>Removals</span>
        <strong>{preview.removals}</strong>
      </div>
    </div>
  </div>

  <div class="card">
    <div class="section-header">
      <div>
        <h2>Relay Notes</h2>
        <p>Track critical tasks before the first live sync.</p>
      </div>
    </div>
    <div class="list">
      <div class="list-item">
        <div class="list-item__meta">
          <strong>Connect TubeShelf</strong>
          <small>Map shelf tags into canonical categories.</small>
        </div>
        <span class="badge secondary">Required</span>
      </div>
      <div class="list-item">
        <div class="list-item__meta">
          <strong>Import YouTube OPML</strong>
          <small>Prime the relay with official exports.</small>
        </div>
        <span class="badge">Queued</span>
      </div>
      <div class="list-item">
        <div class="list-item__meta">
          <strong>Define conflict policy</strong>
          <small>Choose how conflicting lists resolve.</small>
        </div>
        <span class="badge success">Open</span>
      </div>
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
          <button class="btn ghost">Configure</button>
        </div>
      {/each}
    {/if}
  </div>
</div>
