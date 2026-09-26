<script>
  import { env as publicEnv } from '$env/dynamic/public';

  export let data;

  const apiBase = publicEnv.PUBLIC_API_BASE_URL || '/relay';
  const acceptedImportTypes = [
    '.opml',
    '.xml',
    '.zip',
    '.db',
    '.sqlite',
    '.json',
    '.csv',
    '.txt',
    '.list',
    'application/zip',
    'application/x-zip-compressed',
    'application/json',
    'application/xml',
    'text/xml',
    'text/csv',
    'text/plain'
  ].join(',');
  const maxUploadBytes = 10 * 1024 * 1024;
  const maxUploadSizeLabel = '10 MB';
  const supportedApplications = [
    {
      name: 'YouTube / Google Takeout',
      formats: ['.opml', '.xml'],
      notes: 'Subscription OPML exports'
    },
    {
      name: 'NewPipe',
      formats: ['.zip', '.db', '.sqlite', '.json'],
      notes: 'ZIP backup (keeps channel groups), SQLite DB, and JSON exports'
    },
    {
      name: 'FreeTube',
      formats: ['.db', '.json'],
      notes: 'Subscription/profile exports; profiles become groups'
    },
    {
      name: 'Invidious',
      formats: ['.json'],
      notes: 'Array/object exports including nested data'
    },
    {
      name: 'TubeShelf / compatible tools',
      formats: ['.json'],
      notes: 'Lists (become groups) and subscriptions/items/channels/data JSON'
    },
    {
      name: 'Generic channel lists',
      formats: ['.csv', '.txt', '.list'],
      notes: 'Channel IDs or URLs, optional title column'
    }
  ];

  let imports = data?.imports ?? [];
  let fileInput;
  let selectedFile = null;
  let isDragging = false;
  let dragDepth = 0;

  let uploading = false;
  let uploadStatus = 'idle';
  let uploadMessage = '';
  let uploadResult = null;

  let loadingHistory = false;
  let historyError = '';

  $: availability = {
    youtube: data?.integrationAvailability?.youtube !== false,
    newpipe: data?.integrationAvailability?.newpipe !== false
  };

  $: canImportAnything = availability.youtube || availability.newpipe;
  $: selectedFileHint = selectedFile
    ? `${selectedFile.name} · ${formatBytes(selectedFile.size)}`
    : 'Choose a file or drop it here.';
  $: likelyFormat = selectedFile ? guessFileTypeLabel(selectedFile.name) : '';

  const resetUploadFeedback = () => {
    uploadStatus = 'idle';
    uploadMessage = '';
    uploadResult = null;
  };

  const setSelectedFile = (file) => {
    resetUploadFeedback();

    if (!file) {
      selectedFile = null;
      return true;
    }

    if (Number(file.size || 0) > maxUploadBytes) {
      selectedFile = null;
      uploadStatus = 'error';
      uploadMessage = `File exceeds ${maxUploadSizeLabel}. Upload a file up to ${maxUploadSizeLabel}.`;
      return false;
    }

    selectedFile = file;
    return true;
  };

  const onFileInputChange = (event) => {
    const ok = setSelectedFile(event.currentTarget.files?.[0] ?? null);
    if (!ok && event.currentTarget) {
      event.currentTarget.value = '';
    }
  };

  const openFilePicker = () => {
    if (!canImportAnything) return;
    fileInput?.click();
  };

  const onDropZoneKeyDown = (event) => {
    if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault();
      openFilePicker();
    }
  };

  const onDragEnter = (event) => {
    event.preventDefault();
    if (!canImportAnything) return;
    dragDepth += 1;
    isDragging = true;
  };

  const onDragOver = (event) => {
    event.preventDefault();
    if (!canImportAnything) return;
    isDragging = true;
  };

  const onDragLeave = (event) => {
    event.preventDefault();
    if (!canImportAnything) return;
    dragDepth = Math.max(0, dragDepth - 1);
    if (dragDepth === 0) {
      isDragging = false;
    }
  };

  const onDrop = (event) => {
    event.preventDefault();
    dragDepth = 0;
    isDragging = false;
    if (!canImportAnything) return;

    const files = Array.from(event.dataTransfer?.files ?? []);
    if (files.length === 0) {
      return;
    }

    const accepted = setSelectedFile(files[0]);

    if (accepted && files.length > 1) {
      uploadStatus = 'error';
      uploadMessage = 'Drop one file at a time. Using the first file only.';
    }
  };

  const clearSelectedFile = () => {
    setSelectedFile(null);
    if (fileInput) fileInput.value = '';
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

  const uploadImport = async () => {
    if (!canImportAnything) {
      uploadStatus = 'error';
      uploadMessage = 'All imports are disabled by an administrator.';
      return;
    }
    if (!selectedFile) {
      uploadStatus = 'error';
      uploadMessage = 'Choose or drop an import file first.';
      return;
    }
    if (Number(selectedFile.size || 0) > maxUploadBytes) {
      uploadStatus = 'error';
      uploadMessage = `File exceeds ${maxUploadSizeLabel}. Upload a file up to ${maxUploadSizeLabel}.`;
      return;
    }

    uploading = true;
    resetUploadFeedback();

    const body = new FormData();
    body.append('file', selectedFile, selectedFile.name);

    try {
      const res = await fetch(`${apiBase}/api/imports/auto`, {
        method: 'POST',
        body
      });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload?.error || `Upload failed with ${res.status}`);
      }

      uploadResult = payload;
      uploadStatus = 'success';
      if (payload.applied === false) {
        uploadMessage = `Parsed ${payload.subscriptionCount ?? 0} subscriptions from ${formatSource(
          payload.detectedSource || payload.source
        )} - held for review because auto-merge imports is off. Apply it below, or in Settings turn auto-merge on to skip this step.`;
      } else {
        uploadMessage = `Imported ${payload.subscriptionCount ?? 0} subscriptions from ${formatSource(
          payload.detectedSource || payload.source
        )}.`;
      }
      await loadHistory();
    } catch (error) {
      uploadStatus = 'error';
      uploadMessage = error?.message || 'Failed to import file.';
    } finally {
      uploading = false;
    }
  };

  let applying = false;

  const applyPendingImport = async () => {
    if (!uploadResult?.subscriptions?.length) return;

    applying = true;
    try {
      const res = await fetch(`${apiBase}/api/sync/subscriptions`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          source: uploadResult.detectedSource || uploadResult.source,
          subscriptions: uploadResult.subscriptions
        })
      });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload?.error || `Apply failed with ${res.status}`);
      }

      uploadStatus = 'success';
      uploadMessage = `Applied. Canonical list now has ${payload.resultCount ?? '?'} subscriptions.`;
      uploadResult = { ...uploadResult, applied: true, subscriptions: undefined };
      await loadHistory();
    } catch (error) {
      uploadStatus = 'error';
      uploadMessage = error?.message || 'Failed to apply import.';
    } finally {
      applying = false;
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
      case 'youtube-opml':
        return 'YouTube OPML';
      case 'invidious':
        return 'Invidious';
      case 'tubeshelf':
        return 'TubeShelf';
      case 'freetube':
        return 'FreeTube';
      case 'csv':
        return 'CSV list';
      case 'list':
        return 'Text list';
      case 'json':
        return 'Generic JSON';
      case 'auto':
        return 'Auto';
      default:
        return value || 'Unknown';
    }
  };

  const formatImportType = (value) => {
    switch ((value || '').toLowerCase()) {
      case 'sqlite':
        return 'SQLite DB';
      case 'opml':
        return 'OPML/XML';
      case 'zip':
        return 'ZIP backup';
      case 'json':
        return 'JSON';
      case 'csv':
        return 'CSV';
      case 'text':
      case 'list':
        return 'Text';
      default:
        return value || 'Auto';
    }
  };

  const guessFileTypeLabel = (name) => {
    const lower = (name || '').toLowerCase();
    if (!lower) return '';
    if (lower.endsWith('.opml') || lower.endsWith('.xml')) return 'Likely OPML / XML';
    if (lower.endsWith('.zip')) return 'Likely NewPipe ZIP backup';
    if (lower.endsWith('.db') && lower.includes('freetube')) return 'Likely FreeTube subscriptions/profiles export';
    if (lower.endsWith('.db') || lower.endsWith('.sqlite')) return 'Likely NewPipe SQLite backup';
    if (lower.endsWith('.json')) {
      if (lower.includes('newpipe')) return 'Likely NewPipe JSON export';
      if (lower.includes('invidious')) return 'Likely Invidious JSON export';
      if (lower.includes('freetube')) return 'Likely FreeTube JSON export';
      return 'Likely JSON export';
    }
    if (lower.endsWith('.csv')) return 'Likely CSV subscription list';
    if (lower.endsWith('.txt') || lower.endsWith('.list')) return 'Likely text channel list';
    return 'Format will be auto-detected';
  };
</script>

<div class="section-header">
  <div>
    <h1>Imports</h1>
    <p>Import subscription exports and review recent import history.</p>
  </div>
  <div class="section-actions">
    <button class="btn ghost" type="button" on:click={loadHistory} disabled={loadingHistory}>
      {loadingHistory ? 'Refreshing…' : 'Refresh history'}
    </button>
  </div>
</div>

<div class="card import-card">
  <div class="import-card__header">
    <div class="import-card__heading">
      <h2>Upload</h2>
    </div>
    <details class="support-popout">
      <summary class="support-popout__trigger" aria-label="Show supported formats">
        ?
      </summary>
      <div class="support-popout__panel">
        <h3>Supported formats</h3>
        <p>Drop one file at a time. Format detection and legacy-key compatibility are automatic.</p>
        <ul class="support-popout__list">
          {#each supportedApplications as app}
            <li>
              <div>
                <strong>{app.name}</strong>
                <small>{app.notes}</small>
              </div>
              <span>{app.formats.join(', ')}</span>
            </li>
          {/each}
        </ul>
      </div>
    </details>
  </div>

  {#if !canImportAnything}
    <div class="notice" role="alert">All imports are disabled by an administrator.</div>
  {:else if !availability.youtube || !availability.newpipe}
    <div class="notice notice--soft" role="status">
      {#if !availability.youtube && availability.newpipe}
        OPML imports are disabled. App-format imports (NewPipe/FreeTube/Invidious/etc.) are still available.
      {:else if availability.youtube && !availability.newpipe}
        App-format imports are disabled. OPML imports are still available.
      {/if}
    </div>
  {/if}

  <div
    class={`dropzone ${isDragging ? 'dropzone--active' : ''} ${!canImportAnything ? 'dropzone--disabled' : ''}`}
    role="button"
    tabindex={canImportAnything ? 0 : -1}
    aria-disabled={!canImportAnything}
    aria-label="Choose an import file or drop it here"
    on:click={openFilePicker}
    on:keydown={onDropZoneKeyDown}
    on:dragenter={onDragEnter}
    on:dragover={onDragOver}
    on:dragleave={onDragLeave}
    on:drop={onDrop}
  >
    <input
      bind:this={fileInput}
      class="visually-hidden"
      type="file"
      accept={acceptedImportTypes}
      on:change={onFileInputChange}
      disabled={!canImportAnything || uploading}
    />

    <div class="dropzone__icon" aria-hidden="true">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">
        <path d="M7.5 17.5a3.5 3.5 0 1 1 .7-6.93 4.7 4.7 0 0 1 9.22.93A2.8 2.8 0 1 1 17.2 17.5H7.5Z" />
        <path d="M12 14.6v-4.1" />
        <path d="m10.35 12.15 1.65-1.65 1.65 1.65" />
      </svg>
    </div>

    <div class="dropzone__content">
      <strong>{selectedFile ? 'Click to replace or drag and drop' : 'Click to upload or drag and drop'}</strong>
      <p>{selectedFile ? `${formatBytes(selectedFile.size)}${likelyFormat ? ` • ${likelyFormat}` : ''}` : `Max file size ${maxUploadSizeLabel}`}</p>
    </div>
  </div>

  {#if selectedFile}
    <div class="upload-selection" role="status" aria-live="polite">
      <span class="upload-selection__name">{selectedFileHint}</span>
      <button class="btn ghost" type="button" on:click={clearSelectedFile} disabled={uploading}>Clear</button>
    </div>
  {/if}

  <div class="import-actions">
    <button
      type="button"
      class="btn primary"
      on:click={uploadImport}
      disabled={!canImportAnything || uploading || !selectedFile}
    >
      {uploading ? 'Importing…' : 'Import file'}
    </button>
    <span class="helper">Successful imports add new channels and keep your existing channels.</span>
  </div>

  {#if uploadMessage}
    <div class={`notice ${uploadStatus === 'success' ? 'notice--success' : ''}`} role={uploadStatus === 'error' ? 'alert' : 'status'}>
      {uploadMessage}
    </div>
  {/if}

  {#if uploadResult}
    <div class="result-card" role="status" aria-live="polite">
      <div class="result-card__header">
        <div>
          <h3>Import summary</h3>
          <p>
            {formatSource(uploadResult.detectedSource || uploadResult.source)} ·
            {formatImportType(uploadResult.detectedFormat || uploadResult.format)} ·
            {uploadResult.fileName || selectedFile?.name}
          </p>
        </div>
        <div class="result-card__actions">
          <span class={`badge ${uploadResult.applied === false ? 'secondary' : 'success'}`}>
            {uploadResult.subscriptionCount ?? 0} channels
          </span>
          {#if uploadResult.applied === false}
            <button type="button" class="btn primary" on:click={applyPendingImport} disabled={applying}>
              {applying ? 'Applying…' : 'Apply this import'}
            </button>
          {/if}
        </div>
      </div>

      {#if uploadResult?.diff?.summary}
        <div class="summary-grid">
          <div class="summary-item">
            <small>Added</small>
            <strong>+{uploadResult.diff.summary.added ?? 0}</strong>
          </div>
          <div class="summary-item">
            <small>Removed</small>
            <strong>-{uploadResult.diff.summary.removed ?? 0}</strong>
          </div>
          <div class="summary-item">
            <small>Updated</small>
            <strong>~{uploadResult.diff.summary.updated ?? 0}</strong>
          </div>
          <div class="summary-item">
            <small>Unchanged</small>
            <strong>={uploadResult.diff.summary.unchanged ?? 0}</strong>
          </div>
        </div>
      {/if}

      {#if uploadResult?.warnings?.length}
        <div class="warning-list">
          <strong>Compatibility notes</strong>
          <ul>
            {#each uploadResult.warnings as warning}
              <li>{warning}</li>
            {/each}
          </ul>
        </div>
      {/if}

      {#if uploadResult?.tableCounts && Object.keys(uploadResult.tableCounts).length > 0}
        <div class="table-counts">
          <strong>Detected tables</strong>
          <div class="support-grid">
            {#each Object.entries(uploadResult.tableCounts) as [name, count]}
              <span class="pill">{name}: {count}</span>
            {/each}
          </div>
        </div>
      {/if}
    </div>
  {/if}
</div>

<div class="card">
  <div class="section-header">
    <div>
      <h2>Import History</h2>
      <p>Recent imports and detected formats.</p>
    </div>
  </div>

  {#if historyError}
    <div class="notice" role="alert">{historyError}</div>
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
          <small>Use the uploader above to import OPML, app backups, or JSON/CSV lists.</small>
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

<style>
  .import-card {
    display: grid;
    gap: 1rem;
  }

  .import-card__header {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 1rem;
    position: relative;
  }

  .import-card__heading h2 {
    margin: 0;
  }

  .import-card__heading p {
    margin: 0.35rem 0 0;
    max-width: 70ch;
  }

  .support-popout {
    position: relative;
    flex: 0 0 auto;
  }

  .support-popout[open] {
    z-index: 2;
  }

  .support-popout__trigger {
    list-style: none;
    width: 2.1rem;
    height: 2.1rem;
    border-radius: 999px;
    border: 1px solid rgba(255, 255, 255, 0.16);
    background: rgba(255, 255, 255, 0.03);
    color: rgba(255, 255, 255, 0.92);
    display: grid;
    place-items: center;
    font-weight: 700;
    cursor: pointer;
    user-select: none;
  }

  .support-popout__trigger:hover {
    border-color: rgba(255, 255, 255, 0.28);
    background: rgba(255, 255, 255, 0.05);
  }

  .support-popout__trigger:focus-visible {
    outline: 2px solid rgba(255, 190, 130, 0.8);
    outline-offset: 2px;
  }

  .support-popout__trigger::-webkit-details-marker {
    display: none;
  }

  .support-popout__panel {
    position: absolute;
    top: calc(100% + 0.5rem);
    right: 0;
    width: min(34rem, calc(100vw - 4rem));
    border: 1px solid rgba(255, 255, 255, 0.12);
    border-radius: 0.95rem;
    background: rgba(14, 20, 28, 0.98);
    box-shadow: 0 12px 40px rgba(0, 0, 0, 0.35);
    padding: 0.9rem;
    display: grid;
    gap: 0.55rem;
  }

  .support-popout__panel h3 {
    margin: 0;
    font-size: 1rem;
  }

  .support-popout__panel > p {
    margin: 0;
    opacity: 0.8;
    font-size: 0.9rem;
  }

  .support-popout__list {
    list-style: none;
    margin: 0.15rem 0 0;
    padding: 0;
    display: grid;
    gap: 0.45rem;
    max-height: 20rem;
    overflow: auto;
  }

  .support-popout__list li {
    display: grid;
    grid-template-columns: 1fr auto;
    gap: 0.75rem;
    align-items: center;
    border: 1px solid rgba(255, 255, 255, 0.06);
    border-radius: 0.75rem;
    background: rgba(255, 255, 255, 0.02);
    padding: 0.65rem 0.75rem;
  }

  .support-popout__list strong {
    display: block;
  }

  .support-popout__list small {
    display: block;
    margin-top: 0.15rem;
    opacity: 0.72;
  }

  .support-popout__list span {
    font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
    font-size: 0.78rem;
    opacity: 0.9;
    text-align: right;
    white-space: nowrap;
  }

  .pill {
    display: inline-flex;
    align-items: center;
    border: 1px solid rgba(255, 255, 255, 0.12);
    border-radius: 999px;
    padding: 0.35rem 0.75rem;
    font-size: 0.85rem;
    background: rgba(255, 255, 255, 0.03);
  }

  .dropzone {
    display: grid;
    justify-items: center;
    text-align: center;
    gap: 0.55rem;
    min-height: 11.25rem;
    border: 1px dashed rgba(255, 255, 255, 0.3);
    background: linear-gradient(180deg, rgba(255, 255, 255, 0.02), rgba(255, 255, 255, 0.01));
    border-radius: 0.9rem;
    padding: 1.15rem;
    cursor: pointer;
    transition: border-color 140ms ease, background-color 140ms ease, transform 140ms ease, box-shadow 140ms ease;
  }

  .dropzone:hover {
    border-color: rgba(255, 255, 255, 0.42);
    background-color: rgba(255, 255, 255, 0.03);
  }

  .dropzone:focus-visible {
    outline: 2px solid rgba(255, 190, 130, 0.8);
    outline-offset: 2px;
  }

  .dropzone--active {
    border-color: rgba(255, 190, 130, 0.75);
    background:
      radial-gradient(circle at 50% 10%, rgba(255, 190, 130, 0.12), transparent 60%),
      rgba(255, 255, 255, 0.035);
    box-shadow: inset 0 0 0 1px rgba(255, 190, 130, 0.16);
    transform: translateY(-1px);
  }

  .dropzone--disabled {
    cursor: not-allowed;
    opacity: 0.7;
  }

  .dropzone__icon {
    width: 3.05rem;
    height: 3.05rem;
    border-radius: 999px;
    display: grid;
    place-items: center;
    background: transparent;
    border: 1px solid rgba(255, 255, 255, 0.16);
    color: rgba(255, 255, 255, 0.9);
  }

  .dropzone__icon svg {
    width: 1.2rem;
    height: 1.2rem;
  }

  .dropzone__content {
    display: grid;
    gap: 0.2rem;
    justify-items: center;
  }

  .dropzone__content strong {
    font-size: 0.95rem;
    font-weight: 500;
    text-decoration: underline;
    text-underline-offset: 0.14em;
  }

  .dropzone__content p {
    margin: 0;
    opacity: 0.72;
    font-size: 0.78rem;
  }

  .upload-selection {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    gap: 0.5rem;
    align-items: center;
    border: 1px solid rgba(255, 255, 255, 0.08);
    border-radius: 0.8rem;
    background: rgba(255, 255, 255, 0.02);
    padding: 0.55rem 0.7rem;
  }

  .upload-selection__name {
    min-width: 0;
    font-size: 0.9rem;
    opacity: 0.88;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .import-actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.75rem;
  }

  .import-actions .helper {
    opacity: 0.75;
  }

  .support-grid {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
  }

  .result-card {
    border: 1px solid rgba(255, 255, 255, 0.1);
    border-radius: 1rem;
    background: rgba(255, 255, 255, 0.02);
    padding: 1rem;
    display: grid;
    gap: 0.9rem;
  }

  .result-card__header {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 1rem;
  }

  .result-card__header h3 {
    margin: 0;
  }

  .result-card__header p {
    margin: 0.35rem 0 0;
    opacity: 0.85;
  }

  .result-card__actions {
    display: flex;
    align-items: center;
    gap: 0.75rem;
    flex-wrap: wrap;
    justify-content: flex-end;
  }

  .summary-grid {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 0.75rem;
  }

  .summary-item {
    border: 1px solid rgba(255, 255, 255, 0.08);
    border-radius: 0.85rem;
    background: rgba(255, 255, 255, 0.02);
    padding: 0.7rem 0.8rem;
    display: grid;
    gap: 0.2rem;
  }

  .summary-item small {
    opacity: 0.75;
    text-transform: uppercase;
    letter-spacing: 0.06em;
  }

  .summary-item strong {
    font-size: 1.15rem;
  }

  .warning-list {
    border-top: 1px solid rgba(255, 255, 255, 0.08);
    padding-top: 0.75rem;
  }

  .warning-list strong,
  .table-counts strong {
    display: block;
    margin-bottom: 0.4rem;
  }

  .warning-list ul {
    margin: 0;
    padding-left: 1rem;
    display: grid;
    gap: 0.2rem;
  }

  .table-counts {
    border-top: 1px solid rgba(255, 255, 255, 0.08);
    padding-top: 0.75rem;
  }

  .notice--soft {
    background: rgba(255, 255, 255, 0.025);
    border-color: rgba(255, 255, 255, 0.08);
  }

  .visually-hidden {
    position: absolute;
    width: 1px;
    height: 1px;
    padding: 0;
    margin: -1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
    white-space: nowrap;
    border: 0;
  }

  @media (max-width: 900px) {
    .import-card__header {
      align-items: flex-start;
    }

    .support-popout__panel {
      width: min(32rem, calc(100vw - 3rem));
    }

    .support-popout__list li {
      grid-template-columns: 1fr;
      align-items: start;
    }

    .support-popout__list span {
      text-align: left;
      white-space: normal;
    }

    .dropzone {
      min-height: 10.5rem;
    }

    .dropzone__icon {
      width: 2.8rem;
      height: 2.8rem;
    }

    .result-card__header {
      flex-direction: column;
      align-items: stretch;
    }

    .summary-grid {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
  }

  @media (max-width: 560px) {
    .import-card__header {
      gap: 0.75rem;
    }

    .import-card__heading p {
      max-width: 100%;
    }

    .support-popout__panel {
      right: -0.35rem;
      width: calc(100vw - 2rem);
    }

    .upload-selection__name {
      width: 100%;
      white-space: normal;
    }

    .summary-grid {
      grid-template-columns: 1fr;
    }
  }
</style>
