<script>
  import { env as publicEnv } from '$env/dynamic/public';

  export let data;

  const apiBase = publicEnv.PUBLIC_API_BASE_URL || '/relay';

  let imports = data?.imports ?? [];

  let youtubeFile = null;
  let youtubeUploading = false;
  let youtubeStatus = 'idle';
  let youtubeMessage = '';
  let youtubeResult = null;

  let newpipeFile = null;
  let newpipeUploading = false;
  let newpipeStatus = 'idle';
  let newpipeMessage = '';
  let newpipeResult = null;

  let loadingHistory = false;
  let historyError = '';

  $: availability = {
    youtube: data?.integrationAvailability?.youtube !== false,
    newpipe: data?.integrationAvailability?.newpipe !== false
  };

  const pickYouTubeFile = (event) => {
    youtubeFile = event.currentTarget.files?.[0] ?? null;
    youtubeStatus = 'idle';
    youtubeMessage = '';
    youtubeResult = null;
  };

  const pickNewPipeFile = (event) => {
    newpipeFile = event.currentTarget.files?.[0] ?? null;
    newpipeStatus = 'idle';
    newpipeMessage = '';
    newpipeResult = null;
  };

  const loadHistory = async () => {
    loadingHistory = true;
    historyError = '';
    try {
      const res = await fetch(`${apiBase}/api/imports/history?limit=50`);
      if (!res.ok) {
        const payload = await res.json().catch(() => ({}));
        throw new Error(payload?.error || `History failed with ${res.status}`);
      }
      const payload = await res.json();
      imports = payload?.imports ?? [];
    } catch (error) {
      historyError = error?.message || 'Failed to load import history.';
    } finally {
      loadingHistory = false;
    }
  };

  const uploadYouTubeOPML = async () => {
    if (!availability.youtube) {
      youtubeStatus = 'error';
      youtubeMessage = 'YouTube import is disabled by an administrator.';
      return;
    }
    if (!youtubeFile) {
      youtubeStatus = 'error';
      youtubeMessage = 'Choose an OPML file first.';
      return;
    }

    youtubeUploading = true;
    youtubeStatus = 'idle';
    youtubeMessage = '';
    youtubeResult = null;

    const body = new FormData();
    body.append('file', youtubeFile, youtubeFile.name);

    try {
      const res = await fetch(`${apiBase}/api/imports/opml`, {
        method: 'POST',
        body
      });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload?.error || `Upload failed with ${res.status}`);
      }

      youtubeResult = payload;
      youtubeStatus = 'success';
      youtubeMessage = `Imported ${payload.subscriptionCount ?? 0} subscriptions from OPML.`;
      await loadHistory();
    } catch (error) {
      youtubeStatus = 'error';
      youtubeMessage = error?.message || 'Failed to import OPML.';
    } finally {
      youtubeUploading = false;
    }
  };

  const uploadNewPipe = async () => {
    if (!availability.newpipe) {
      newpipeStatus = 'error';
      newpipeMessage = 'NewPipe import is disabled by an administrator.';
      return;
    }
    if (!newpipeFile) {
      newpipeStatus = 'error';
      newpipeMessage = 'Choose a NewPipe export first.';
      return;
    }

    newpipeUploading = true;
    newpipeStatus = 'idle';
    newpipeMessage = '';
    newpipeResult = null;

    const body = new FormData();
    body.append('file', newpipeFile, newpipeFile.name);

    try {
      const res = await fetch(`${apiBase}/api/imports/newpipe`, {
        method: 'POST',
        body
      });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload?.error || `Upload failed with ${res.status}`);
      }

      newpipeResult = payload;
      newpipeStatus = 'success';
      newpipeMessage = `Imported ${payload.subscriptionCount ?? 0} subscriptions from NewPipe.`;
      await loadHistory();
    } catch (error) {
      newpipeStatus = 'error';
      newpipeMessage = error?.message || 'Failed to import NewPipe export.';
    } finally {
      newpipeUploading = false;
    }
  };

  const formatBytes = (value) => {
    if (!value || Number.isNaN(value)) return '0 B';
    const units = ['B', 'KB', 'MB', 'GB'];
    let size = Number(value);
    let unitIdx = 0;
    while (size >= 1024 && unitIdx < units.length - 1) {
      size /= 1024;
      unitIdx += 1;
    }
    return `${size.toFixed(size >= 10 || unitIdx === 0 ? 0 : 1)} ${units[unitIdx]}`;
  };

  const formatSource = (value) => {
    switch ((value || '').toLowerCase()) {
      case 'newpipe':
        return 'NewPipe';
      case 'opml':
        return 'YouTube OPML';
      default:
        return value || 'Unknown';
    }
  };
</script>

<div class="section-header">
  <div>
    <h1>Imports</h1>
    <p>Ingest official exports and backups into your canonical subscription list.</p>
  </div>
  <div class="section-actions">
    <button class="btn ghost" type="button" on:click={loadHistory} disabled={loadingHistory}>
      {loadingHistory ? 'Refreshing…' : 'Refresh history'}
    </button>
  </div>
</div>

<div class="grid-2">
  <div class="card">
    <span>YouTube</span>
    <h3>OPML import</h3>
    <p>Upload a YouTube/Takeout OPML export to replace the canonical list.</p>

    {#if !availability.youtube}
      <div class="notice">YouTube import is disabled globally by an administrator.</div>
    {/if}

    <div class="form-grid">
      <label class="field">
        OPML file
        <input type="file" accept=".opml,.xml,text/xml,application/xml" on:change={pickYouTubeFile} />
        <small class="helper">
          {youtubeFile ? youtubeFile.name : 'Select a `.opml` export file from YouTube/Takeout.'}
        </small>
      </label>
    </div>

    <button
      type="button"
      class="btn primary"
      on:click={uploadYouTubeOPML}
      disabled={!availability.youtube || youtubeUploading || !youtubeFile}
    >
      {youtubeUploading ? 'Importing…' : 'Import OPML'}
    </button>

    {#if youtubeMessage}
      <div class={`notice ${youtubeStatus === 'success' ? 'notice--success' : ''}`}>{youtubeMessage}</div>
    {/if}

    {#if youtubeResult?.diff?.summary}
      <div class="list">
        <div class="list-item">
          <div class="list-item__meta">
            <strong>Import summary</strong>
            <small>
              +{youtubeResult.diff.summary.added} ·
              -{youtubeResult.diff.summary.removed} ·
              ={youtubeResult.diff.summary.unchanged} ·
              ~{youtubeResult.diff.summary.updated}
            </small>
          </div>
          <span class="badge success">{youtubeResult.subscriptionCount ?? 0} channels</span>
        </div>
      </div>
    {/if}
  </div>

  <div class="card">
    <span>NewPipe</span>
    <h3>Backup import</h3>
    <p>Upload a NewPipe `.zip`, `.db`, or JSON export file.</p>

    {#if !availability.newpipe}
      <div class="notice">NewPipe import is disabled globally by an administrator.</div>
    {/if}

    <div class="form-grid">
      <label class="field">
        Backup file
        <input
          type="file"
          accept=".zip,.db,.json,application/zip,application/x-zip-compressed,application/json"
          on:change={pickNewPipeFile}
        />
        <small class="helper">
          {newpipeFile ? newpipeFile.name : 'Select your NewPipe export archive/database file.'}
        </small>
      </label>
    </div>

    <button
      type="button"
      class="btn primary"
      on:click={uploadNewPipe}
      disabled={!availability.newpipe || newpipeUploading || !newpipeFile}
    >
      {newpipeUploading ? 'Importing…' : 'Import NewPipe backup'}
    </button>

    {#if newpipeMessage}
      <div class={`notice ${newpipeStatus === 'success' ? 'notice--success' : ''}`}>{newpipeMessage}</div>
    {/if}

    {#if newpipeResult?.diff?.summary}
      <div class="list">
        <div class="list-item">
          <div class="list-item__meta">
            <strong>Import summary</strong>
            <small>
              +{newpipeResult.diff.summary.added} ·
              -{newpipeResult.diff.summary.removed} ·
              ={newpipeResult.diff.summary.unchanged} ·
              ~{newpipeResult.diff.summary.updated}
            </small>
          </div>
          <span class="badge success">{newpipeResult.subscriptionCount ?? 0} channels</span>
        </div>
      </div>
    {/if}
  </div>
</div>

<div class="card">
  <div class="section-header">
    <div>
      <h2>Import Queue</h2>
      <p>Recent imports and their outcomes.</p>
    </div>
  </div>

  {#if historyError}
    <div class="notice">{historyError}</div>
  {/if}

  {#if loadingHistory}
    <div class="list">
      <div class="list-item">
        <div class="list-item__meta">
          <strong>Loading imports…</strong>
          <small>Reading import history.</small>
        </div>
      </div>
    </div>
  {:else if imports.length === 0}
    <div class="list">
      <div class="list-item">
        <div class="list-item__meta">
          <strong>No imports yet.</strong>
          <small>Run your first OPML or NewPipe import.</small>
        </div>
        <span class="badge">Empty</span>
      </div>
    </div>
  {:else}
    <div class="list">
      {#each imports as item}
        <div class="list-item">
          <div class="list-item__meta">
            <strong>{item.fileName || item.id}</strong>
            <small>
              {formatSource(item.source)} · {item.subscriptionCount ?? 0} subscriptions ·
              {formatBytes(item.size)} · {new Date(item.receivedAt).toLocaleString()}
            </small>
          </div>
          <span class="badge secondary">{item.status || 'imported'}</span>
        </div>
      {/each}
    </div>
  {/if}
</div>
