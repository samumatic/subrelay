<script>
  export let data;
  const preview = data.preview ?? { additions: 0, updates: 0, removals: 0 };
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
        <h2>Next Sync Preview</h2>
        <p>Estimated changes based on latest connector data.</p>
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
      <p>Recent sync runs will appear here.</p>
    </div>
  </div>
  <div class="list">
    <div class="list-item">
      <div class="list-item__meta">
        <strong>No runs yet.</strong>
        <small>Trigger your first sync to populate history.</small>
      </div>
      <span class="badge">Empty</span>
    </div>
  </div>
</div>
