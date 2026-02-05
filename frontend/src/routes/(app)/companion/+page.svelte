<script>
  import { env as publicEnv } from '$env/dynamic/public';
  export let data;

  let file;
  let status = 'idle';
  let message = '';
  let details = null;

  const apiBase = publicEnv.PUBLIC_API_BASE_URL || '/relay';

  const handlePick = (event) => {
    const selected = event.currentTarget.files?.[0];
    file = selected;
    status = 'idle';
    message = '';
    details = null;
  };

  const handleUpload = async () => {
    if (!file) {
      message = 'Select a NewPipe export first.';
      status = 'error';
      return;
    }

    status = 'uploading';
    message = '';

    const body = new FormData();
    body.append('file', file, file.name);

    try {
      const res = await fetch(`${apiBase}/api/imports/newpipe`, {
        method: 'POST',
        body
      });

      if (!res.ok) {
        throw new Error(`Upload failed with ${res.status}`);
      }

      const payload = await res.json();
      status = 'success';
      details = payload;
      message = 'Import received. Review changes on desktop.';
    } catch (error) {
      status = 'error';
      message = error?.message || 'Upload failed.';
    }
  };
</script>

<div class="companion-hero">
  <span class="badge secondary">Mobile upload</span>
  <h1>NewPipe import</h1>
  <p>Use this screen as your quick phone bridge to SubRelay.</p>
</div>

{#if !data?.newpipeEnabled}
  <div class="companion-panel">
    <div class="notice">
      {#if !data?.newpipeAvailable}
        NewPipe integration is currently disabled by an administrator.
      {:else}
        NewPipe upload is currently disabled for your account. Enable it in Integrations first.
      {/if}
    </div>
    <a class="btn ghost wide" href="/connectors">Open Integrations</a>
  </div>
{:else}
  <div class="companion-panel">
    <ol class="companion-steps">
      <li class="companion-step">
        <span class="step-index">1</span>
        <div class="step-body">
          <strong>Export database</strong>
          <small>NewPipe → Settings → Backup and restore → Export database</small>
        </div>
      </li>
      <li class="companion-step">
        <span class="step-index">2</span>
        <div class="step-body">
          <strong>Select the ZIP</strong>
          <small>Pick the newest file in Downloads</small>
        </div>
      </li>
      <li class="companion-step">
        <span class="step-index">3</span>
        <div class="step-body">
          <strong>Upload to SubRelay</strong>
          <small>We merge into the canonical list</small>
        </div>
      </li>
    </ol>

    <label class="upload-label">
      <input
        class="upload-input"
        type="file"
        accept="application/zip,application/x-zip-compressed,.zip,.db,application/json,.json"
        on:change={handlePick}
      />
      <span class="upload-title">{file ? file.name : 'Tap to choose NewPipe export'}</span>
      <span class="upload-sub">ZIP database (preferred) or JSON subscriptions.</span>
    </label>

    <button type="button" class="btn primary wide" on:click={handleUpload} disabled={status === 'uploading'}>
      {status === 'uploading' ? 'Uploading…' : 'Upload'}
    </button>

    {#if message}
      <div class={`notice ${status === 'success' ? 'notice--success' : ''}`}>{message}</div>
    {/if}

    {#if details}
      <div class="companion-summary">
        <div>
          <strong>{details.fileName}</strong>
          <small>{details.size} bytes · {details.status}</small>
          {#if details.subscriptionCount !== undefined}
            <small>
              {details.subscriptionCount} subscriptions · {Object.keys(details.tableCounts ?? {}).length} tables
            </small>
          {/if}
          {#if details.diff?.summary}
            <small>
              +{details.diff.summary.added} ·
              -{details.diff.summary.removed} ·
              ={details.diff.summary.unchanged} ·
              ~{details.diff.summary.updated}
            </small>
          {/if}
        </div>
        <span class="badge success">Received</span>
      </div>
    {/if}
  </div>
{/if}
