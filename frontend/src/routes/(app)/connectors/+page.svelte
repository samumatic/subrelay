<script>
  export let data;
  const connectors = data.connectors ?? [];
</script>

<div class="section-header">
  <div>
    <h1>Connectors</h1>
    <p>Manage import/export adapters for every frontend.</p>
  </div>
  <div class="section-actions">
    <button class="btn primary">Add connector</button>
    <button class="btn ghost">Run scan</button>
  </div>
</div>

<div class="card">
  <div class="section-header">
    <div>
      <h2>Connector List</h2>
      <p>Each connector can be configured independently.</p>
    </div>
    <span class="badge secondary">{connectors.length} total</span>
  </div>

  <div class="table">
    {#if connectors.length === 0}
      <div class="list-item">
        <div class="list-item__meta">
          <strong>No connectors configured.</strong>
          <small>Start by adding FreeTube or NewPipe.</small>
        </div>
        <span class="badge">Empty</span>
      </div>
    {:else}
      <div class="table-row" style="font-weight: 700;">
        <header>Name</header>
        <header>Capabilities</header>
        <header>Status</header>
        <header></header>
      </div>
      {#each connectors as connector}
        <div class="table-row">
          <div class="list-item__meta">
            <strong>{connector.name}</strong>
            <small>{connector.category}</small>
          </div>
          <span class="pill">{connector.capabilities?.join(' · ')}</span>
          <span class="badge secondary">{connector.status}</span>
          <button class="btn ghost">Configure</button>
        </div>
      {/each}
    {/if}
  </div>
</div>

<div class="grid-2">
  <div class="card">
    <span>Suggested</span>
    <h3>TubeShelf</h3>
    <p>Map TubeShelf collections into the canonical list and export shelves back.</p>
    <button class="btn primary">Connect TubeShelf</button>
  </div>
  <div class="card">
    <span>Suggested</span>
    <h3>YouTube Import</h3>
    <p>Bring official exports into the relay to seed every frontend.</p>
    <button class="btn ghost">Upload export</button>
  </div>
</div>
