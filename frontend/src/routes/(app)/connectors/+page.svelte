<script>
  import { env as publicEnv } from '$env/dynamic/public';
  import { invalidateAll } from '$app/navigation';
  import { onDestroy, onMount } from 'svelte';

  export let data;

  // Replace/prune act on shared data, so only admins get those toggles.
  $: isAdmin = Boolean(data?.isAdmin);

  const apiBase = publicEnv.PUBLIC_API_BASE_URL || '/relay';
  let availability = {
    newpipe: data?.availability?.newpipe !== false,
    invidious: data?.availability?.invidious !== false,
    tubeshelf: data?.availability?.tubeshelf !== false
  };

  let loading = false;
  let configSaving = false;
  let pullRunning = false;
  let pushRunning = false;

  let noticeStatus = 'idle';
  let noticeMessage = '';
  let pullResult = null;
  let pushResult = null;
  let pullSource = '';
  let pushSource = '';

  let connectorConfig = {
    newpipe: {
      enabled: Boolean(data?.userConnectors?.newpipe?.enabled)
    },
    invidious: {
      enabled: Boolean(data?.userConnectors?.invidious?.enabled),
      instance: data?.userConnectors?.invidious?.instance || ''
    },
    tubeshelf: {
      enabled: Boolean(data?.userConnectors?.tubeshelf?.enabled),
      endpoint: data?.userConnectors?.tubeshelf?.endpoint || '',
      syncWatched: data?.userConnectors?.tubeshelf?.syncWatched !== false
    }
  };

  let invidiousSync = {
    token: '',
    replace: false,
    prune: false
  };

  let tubeshelfSync = {
    replace: false,
    prune: false
  };

  // Kept out of connectorConfig on purpose: that object autosaves on every
  // change, which would save a half-typed key. The saved key is never sent
  // back to the browser - only whether one exists.
  let tubeshelfHasApiKey = Boolean(data?.userConnectors?.tubeshelf?.hasApiKey);
  let tubeshelfApiKeyInput = '';
  let tubeshelfKeySaving = false;

  let lastSavedConnectorConfig = JSON.stringify(connectorConfig);
  let autoSaveTimer = null;
  let connectorStateLoaded = true;

  let activeConfig = null;

  $: configuredCount =
    Number(availability.newpipe && connectorConfig.newpipe.enabled) +
    Number(
      availability.invidious &&
        connectorConfig.invidious.enabled &&
        connectorConfig.invidious.instance.trim().length > 0
    ) +
    Number(
      availability.tubeshelf &&
        connectorConfig.tubeshelf.enabled &&
        connectorConfig.tubeshelf.endpoint.trim().length > 0
    );
  $: configurableCount =
    Number(availability.newpipe) + Number(availability.invidious) + Number(availability.tubeshelf);
  $: newpipeStatus = !availability.newpipe
    ? 'Disabled'
    : connectorConfig.newpipe.enabled
      ? 'Configured'
      : 'Unconfigured';
  $: invidiousConfigured =
    connectorConfig.invidious.enabled && connectorConfig.invidious.instance.trim().length > 0;
  $: invidiousStatus = !availability.invidious
    ? 'Disabled'
    : invidiousConfigured
      ? 'Configured'
      : 'Unconfigured';
  $: tubeshelfConfigured =
    connectorConfig.tubeshelf.enabled && connectorConfig.tubeshelf.endpoint.trim().length > 0;
  $: tubeshelfStatus = !availability.tubeshelf
    ? 'Disabled'
    : tubeshelfConfigured
      ? 'Configured'
      : 'Unconfigured';

  $: tubeshelfScheduler = data?.tubeshelfScheduler || null;
  $: invidiousScheduler = data?.invidiousScheduler || null;

  const formatRelativeTime = (iso) => {
    if (!iso) return '';
    const diffMs = new Date(iso).getTime() - Date.now();
    const minutes = Math.round(diffMs / 60000);
    if (Math.abs(minutes) < 1) return 'moments';
    const abs = Math.abs(minutes);
    const unit = abs < 60 ? `${abs}m` : `${Math.round(abs / 60)}h`;
    return minutes < 0 ? `${unit} ago` : `in ${unit}`;
  };

  $: tubeshelfWatchedHint = (() => {
    const last = tubeshelfScheduler?.lastWatchedSync;
    const count = tubeshelfScheduler?.watchedCount ?? 0;
    const total = `${count} video${count === 1 ? '' : 's'} marked watched`;
    if (!last) return total;
    if (last.status === 'error') {
      return `${total}. Last watched sync ${formatRelativeTime(last.at)} failed and will be retried: ${last.error}`;
    }
    return `${total}. Last watched sync ${formatRelativeTime(last.at)}: ${last.summary?.pulledNew ?? 0} new from TubeShelf, ${last.summary?.pushed ?? 0} sent to it.`;
  })();

  $: tubeshelfAutoSyncHint = (() => {
    if (!tubeshelfScheduler?.enabled) return '';
    if (tubeshelfScheduler.scheduledUserCount === 0) {
      return 'Automatic sync is on, but no user has enabled + configured TubeShelf yet.';
    }
    if (!tubeshelfScheduler.lastSyncAt) {
      return `Automatic sync every ${tubeshelfScheduler.intervalMinutes}m — first run pending.`;
    }
    const last = `Last auto sync ${formatRelativeTime(tubeshelfScheduler.lastSyncAt)}`;
    const status = tubeshelfScheduler.lastSyncStatus === 'error' ? ' (failed)' : '';
    const next = tubeshelfScheduler.nextSyncAt
      ? `, next ${formatRelativeTime(tubeshelfScheduler.nextSyncAt)}`
      : '';
    return `${last}${status}${next}`;
  })();

  const setNotice = (status, message) => {
    noticeStatus = status;
    noticeMessage = message;
  };

  // sentConfig: JSON of the config the request carried. If the user edited the
  // form meanwhile, keep their edits (lastSaved still moves so autosave re-fires).
  const applyUserConnectorPayload = (payload, sentConfig = null) => {
    const settings = payload?.settings ?? payload;
    availability = {
      newpipe:
        payload?.availability?.newpipe !== undefined
          ? Boolean(payload.availability.newpipe)
          : availability.newpipe,
      invidious:
        payload?.availability?.invidious !== undefined
          ? Boolean(payload.availability.invidious)
          : availability.invidious,
      tubeshelf:
        payload?.availability?.tubeshelf !== undefined
          ? Boolean(payload.availability.tubeshelf)
          : availability.tubeshelf
    };
    const savedConfig = {
      newpipe: {
        enabled: Boolean(settings?.newpipe?.enabled)
      },
      invidious: {
        enabled: Boolean(settings?.invidious?.enabled),
        instance: settings?.invidious?.instance || ''
      },
      tubeshelf: {
        enabled: Boolean(settings?.tubeshelf?.enabled),
        endpoint: settings?.tubeshelf?.endpoint || '',
        syncWatched: settings?.tubeshelf?.syncWatched !== false
      }
    };
    if (sentConfig === null || JSON.stringify(connectorConfig) === sentConfig) {
      connectorConfig = savedConfig;
    }
    tubeshelfHasApiKey = Boolean(settings?.tubeshelf?.hasApiKey);
    lastSavedConnectorConfig = JSON.stringify(savedConfig);
    connectorStateLoaded = true;
  };

  const saveTubeShelfApiKey = async ({ clear = false } = {}) => {
    const apiKey = tubeshelfApiKeyInput.trim();
    if (!clear && !apiKey) {
      setNotice('error', 'Paste a TubeShelf API key first.');
      return;
    }
    if (clear && !confirm('Remove the saved TubeShelf API key? Pull, push, and automatic sync will stop working until you add a new one.')) {
      return;
    }

    tubeshelfKeySaving = true;
    const sentConfig = JSON.stringify(connectorConfig);
    try {
      const res = await fetch('/api/user/connectors', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          ...connectorConfig,
          tubeshelf: clear
            ? { ...connectorConfig.tubeshelf, clearApiKey: true }
            : { ...connectorConfig.tubeshelf, apiKey }
        })
      });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to save the TubeShelf API key.');
      }
      applyUserConnectorPayload(payload, sentConfig);
      tubeshelfApiKeyInput = '';
      setNotice('success', clear ? 'TubeShelf API key removed.' : 'TubeShelf API key saved.');
    } catch (error) {
      setNotice('error', error?.message || 'Failed to save the TubeShelf API key.');
    } finally {
      tubeshelfKeySaving = false;
    }
  };

  const loadConnectorState = async () => {
    loading = true;
    try {
      const userConnectorsRes = await fetch('/api/user/connectors');

      if (userConnectorsRes.ok) {
        const payload = await userConnectorsRes.json();
        applyUserConnectorPayload(payload);
      }
    } catch (error) {
      setNotice('error', error?.message || 'Failed to load integrations.');
    } finally {
      loading = false;
    }
  };

  const saveConnectorConfig = async ({ fromAuto = false } = {}) => {
    configSaving = true;
    if (!fromAuto) {
      setNotice('idle', '');
    }

    const sentConfig = JSON.stringify(connectorConfig);
    try {
      const res = await fetch('/api/user/connectors', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: sentConfig
      });
      const payload = await res.json();

      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to save integration settings.');
      }

      applyUserConnectorPayload(payload, sentConfig);

      if (!fromAuto) {
        setNotice('success', 'Integration settings saved.');
      }
      await invalidateAll();
    } catch (error) {
      setNotice('error', error?.message || 'Failed to save integration settings.');
    } finally {
      configSaving = false;
    }
  };

  const queueAutoSave = () => {
    if (autoSaveTimer) {
      clearTimeout(autoSaveTimer);
    }
    autoSaveTimer = setTimeout(() => {
      autoSaveTimer = null;
      if (loading || configSaving) {
        queueAutoSave();
        return;
      }
      if (JSON.stringify(connectorConfig) !== lastSavedConnectorConfig) {
        saveConnectorConfig({ fromAuto: true });
      }
    }, 700);
  };

  const runPull = async () => {
    if (!availability.invidious) {
      setNotice('error', 'Invidious integration is disabled by your administrator.');
      return;
    }
    if (!connectorConfig.invidious.enabled) {
      setNotice('error', 'Enable Invidious first.');
      return;
    }
    if (!connectorConfig.invidious.instance.trim()) {
      setNotice('error', 'Invidious instance is required.');
      return;
    }
    if (!invidiousSync.token.trim()) {
      setNotice('error', 'Invidious token is required.');
      return;
    }

    pullRunning = true;
    pullSource = 'invidious';
    pushResult = null;
    pushSource = '';
    setNotice('idle', '');

    try {
      const res = await fetch(`${apiBase}/api/connectors/invidious/pull`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          instance: connectorConfig.invidious.instance.trim(),
          token: invidiousSync.token.trim(),
          replace: invidiousSync.replace
        })
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to pull from Invidious.');
      }
      pullResult = payload;
      setNotice(
        'success',
        `Pulled ${payload.remoteCount} subscriptions from Invidious. Canonical list now has ${payload.finalCount}.`
      );
      await loadConnectorState();
    } catch (error) {
      setNotice('error', error?.message || 'Failed to pull from Invidious.');
    } finally {
      pullRunning = false;
    }
  };

  const runPush = async () => {
    if (!availability.invidious) {
      setNotice('error', 'Invidious integration is disabled by your administrator.');
      return;
    }
    if (!connectorConfig.invidious.enabled) {
      setNotice('error', 'Enable Invidious first.');
      return;
    }
    if (!connectorConfig.invidious.instance.trim()) {
      setNotice('error', 'Invidious instance is required.');
      return;
    }
    if (!invidiousSync.token.trim()) {
      setNotice('error', 'Invidious token is required.');
      return;
    }

    pushRunning = true;
    pushSource = 'invidious';
    pullResult = null;
    pullSource = '';
    setNotice('idle', '');

    try {
      const res = await fetch(`${apiBase}/api/connectors/invidious/push`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          instance: connectorConfig.invidious.instance.trim(),
          token: invidiousSync.token.trim(),
          prune: invidiousSync.prune
        })
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to push to Invidious.');
      }
      pushResult = payload;
      setNotice(
        'success',
        `Invidious sync complete: +${payload.added} added, -${payload.removed} removed, ${payload.failed} failed.`
      );
    } catch (error) {
      setNotice('error', error?.message || 'Failed to push to Invidious.');
    } finally {
      pushRunning = false;
    }
  };

  const runTubeShelfPull = async () => {
    if (!availability.tubeshelf) {
      setNotice('error', 'TubeShelf integration is disabled by your administrator.');
      return;
    }
    if (!connectorConfig.tubeshelf.enabled) {
      setNotice('error', 'Enable TubeShelf first.');
      return;
    }
    if (!connectorConfig.tubeshelf.endpoint.trim()) {
      setNotice('error', 'TubeShelf endpoint is required.');
      return;
    }

    pullRunning = true;
    pullSource = 'tubeshelf';
    pushResult = null;
    pushSource = '';
    setNotice('idle', '');

    try {
      const res = await fetch(`${apiBase}/api/connectors/tubeshelf/pull`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          endpoint: connectorConfig.tubeshelf.endpoint.trim(),
          replace: tubeshelfSync.replace
        })
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to pull from TubeShelf.');
      }
      pullResult = payload;
      setNotice(
        'success',
        `Pulled ${payload.remoteCount} subscriptions from TubeShelf. Canonical list now has ${payload.finalCount}.`
      );
      await loadConnectorState();
    } catch (error) {
      setNotice('error', error?.message || 'Failed to pull from TubeShelf.');
    } finally {
      pullRunning = false;
    }
  };

  const runTubeShelfPush = async () => {
    if (!availability.tubeshelf) {
      setNotice('error', 'TubeShelf integration is disabled by your administrator.');
      return;
    }
    if (!connectorConfig.tubeshelf.enabled) {
      setNotice('error', 'Enable TubeShelf first.');
      return;
    }
    if (!connectorConfig.tubeshelf.endpoint.trim()) {
      setNotice('error', 'TubeShelf endpoint is required.');
      return;
    }

    pushRunning = true;
    pushSource = 'tubeshelf';
    pullResult = null;
    pullSource = '';
    setNotice('idle', '');

    try {
      const res = await fetch(`${apiBase}/api/connectors/tubeshelf/push`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          endpoint: connectorConfig.tubeshelf.endpoint.trim(),
          prune: tubeshelfSync.prune
        })
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to push to TubeShelf.');
      }
      pushResult = payload;
      setNotice(
        'success',
        `TubeShelf sync complete: +${payload.added} added, -${payload.removed} removed.`
      );
    } catch (error) {
      setNotice('error', error?.message || 'Failed to push to TubeShelf.');
    } finally {
      pushRunning = false;
    }
  };

  const openConfig = (key) => {
    activeConfig = key;
  };

  const openConfigIfAvailable = (key) => {
    if (!availability?.[key]) {
      return;
    }
    openConfig(key);
  };

  const closeConfig = () => {
    activeConfig = null;
  };

  $: if (connectorStateLoaded && JSON.stringify(connectorConfig) !== lastSavedConnectorConfig) {
    queueAutoSave();
  }

  onMount(loadConnectorState);
  onDestroy(() => {
    if (autoSaveTimer) {
      clearTimeout(autoSaveTimer);
    }
  });
</script>

<div class="section-header">
  <div class="section-header__lead">
    <div>
      <h1>Integrations</h1>
      <p>Configure your connectors and import bridges in one place.</p>
    </div>
  </div>
</div>

{#if noticeMessage}
  <div class={`notice ${noticeStatus === 'success' ? 'notice--success' : ''}`}>{noticeMessage}</div>
{/if}

{#if !activeConfig}
  <div class="card">
    <span>Your setup</span>
    <h3>Application configurations</h3>
    <p class="helper">
      Configured {configuredCount} of {configurableCount} available integrations for your account.
      {#if configurableCount < 3}
        Some integrations are disabled globally by your administrator.
      {/if}
    </p>

    <div class="list">
      <div class="list-item">
        <div class="list-item__meta">
          <strong>NewPipe</strong>
          <small>Mobile import</small>
        </div>
        <div class="section-actions">
          <span class="pill">{newpipeStatus}</span>
          <button
            type="button"
            class={`btn muted integration-configure ${availability.newpipe ? '' : 'unavailable'}`}
            on:click={() => openConfigIfAvailable('newpipe')}
            aria-disabled={!availability.newpipe}
          >
            Configure
          </button>
        </div>
      </div>

      <div class="list-item">
        <div class="list-item__meta">
          <strong>Invidious</strong>
          <small>API sync — manual only (auth token is never stored)</small>
        </div>
        <div class="section-actions">
          <span class="pill">{invidiousStatus}</span>
          <button
            type="button"
            class={`btn muted integration-configure ${availability.invidious ? '' : 'unavailable'}`}
            on:click={() => openConfigIfAvailable('invidious')}
            aria-disabled={!availability.invidious}
          >
            Configure
          </button>
        </div>
      </div>

      <div class="list-item">
        <div class="list-item__meta">
          <strong>TubeShelf</strong>
          <small>Endpoint sync{tubeshelfAutoSyncHint ? ` — ${tubeshelfAutoSyncHint}` : ''}</small>
        </div>
        <div class="section-actions">
          <span class="pill">{tubeshelfStatus}</span>
          <button
            type="button"
            class={`btn muted integration-configure ${availability.tubeshelf ? '' : 'unavailable'}`}
            on:click={() => openConfigIfAvailable('tubeshelf')}
            aria-disabled={!availability.tubeshelf}
          >
            Configure
          </button>
        </div>
      </div>
    </div>
  </div>
{:else}
  <div class="card">
    <div class="integration-submenu-head">
      <button type="button" class="btn ghost integration-back" on:click={closeConfig}>
        ← Back
      </button>
    </div>
    <span>Integration settings</span>
    {#if activeConfig === 'newpipe'}
      <h3>NewPipe mobile import</h3>
      {#if !availability.newpipe}
        <div class="notice">This integration is disabled globally by an administrator.</div>
      {:else}
        <div class="form-grid">
          <label class="toggle">
            <div>
              <strong>Enable NewPipe mobile uploads</strong>
              <small>Add SubRelay as a web app on Android to unlock the upload screen quickly.</small>
            </div>
            <input type="checkbox" bind:checked={connectorConfig.newpipe.enabled} />
          </label>

          <div class="integration-guide">
            <div class="integration-guide__header">
              <strong>Quick setup</strong>
            </div>
            <p class="helper">
              Add this page to your Android home screen as a web app; the upload view appears automatically after opening it.
            </p>
            <ol class="integration-guide__steps">
              <li>Open SubRelay in your Android browser and choose <em>Add to Home screen</em>.</li>
              <li>Launch SubRelay from the new home screen icon.</li>
              <li>Follow the displayed upload instructions. If the mobile view is not shown automatically, open your username menu and choose Mobile upload.</li>
            </ol>
          </div>
        </div>
      {/if}
    {/if}

    {#if activeConfig === 'invidious'}
      <h3>Invidious API sync</h3>
      {#if !availability.invidious}
        <div class="notice">This integration is disabled globally by an administrator.</div>
      {:else}
        <div class="notice">
          {invidiousScheduler?.reason ||
            'SubRelay never stores your Invidious auth token, so this only runs when you click Pull or Push below.'}
        </div>
        <div class="form-grid">
          <label class="toggle">
            <div>
              <strong>Enable Invidious sync</strong>
              <small>Allows pull/push operations for your account.</small>
            </div>
            <input type="checkbox" bind:checked={connectorConfig.invidious.enabled} />
          </label>
          <label class="field">
            Invidious instance URL
            <input
              type="url"
              bind:value={connectorConfig.invidious.instance}
              placeholder="https://invidious.example"
            />
            <small class="helper">Used for your pull/push requests.</small>
          </label>
          <label class="field">
            API token
            <input type="password" bind:value={invidiousSync.token} placeholder="Paste Invidious auth token" />
            <small class="helper">Not stored by SubRelay.</small>
          </label>
          {#if isAdmin}
          <label class="toggle">
            <div>
              <strong>Replace canonical list on pull</strong>
              <small>If disabled, only missing channels are added.</small>
            </div>
            <input type="checkbox" bind:checked={invidiousSync.replace} />
          </label>
          {/if}
          {#if isAdmin}
          <label class="toggle">
            <div>
              <strong>Prune remote on push</strong>
              <small>Remove channels from Invidious that are not in SubRelay.</small>
            </div>
            <input type="checkbox" bind:checked={invidiousSync.prune} />
          </label>
          {/if}
        </div>

        <div class="section-actions">
          <button
            type="button"
            class="btn primary"
            on:click={runPull}
            disabled={pullRunning || pushRunning || !connectorConfig.invidious.enabled || !availability.invidious}
          >
            {pullRunning ? 'Pulling…' : 'Pull from Invidious'}
          </button>
          <button
            type="button"
            class="btn ghost"
            on:click={runPush}
            disabled={pushRunning || pullRunning || !connectorConfig.invidious.enabled || !availability.invidious}
          >
            {pushRunning ? 'Pushing…' : 'Push to Invidious'}
          </button>
        </div>
      {/if}
    {/if}

    {#if activeConfig === 'tubeshelf'}
      <h3>TubeShelf endpoint sync</h3>
      {#if !availability.tubeshelf}
        <div class="notice">This integration is disabled globally by an administrator.</div>
      {:else}
        <div class="notice">
          Once enabled with an endpoint below, SubRelay pulls automatically on the
          administrator's configured sync interval{tubeshelfScheduler?.intervalMinutes
            ? ` (every ${tubeshelfScheduler.intervalMinutes}m)`
            : ''} — no need to click Pull yourself.
          {#if tubeshelfAutoSyncHint}<br />{tubeshelfAutoSyncHint}{/if}
        </div>
        <div class="form-grid">
          <label class="toggle">
            <div>
              <strong>Enable TubeShelf sync</strong>
              <small>Allows pull/push operations for your account.</small>
            </div>
            <input type="checkbox" bind:checked={connectorConfig.tubeshelf.enabled} />
          </label>
          <label class="field">
            TubeShelf endpoint URL
            <input
              type="url"
              bind:value={connectorConfig.tubeshelf.endpoint}
              placeholder="https://tubeshelf.example"
            />
            <small class="helper">
              Your TubeShelf's address. TubeShelf lists sync as SubRelay channel groups. Changing
              to a different host removes a saved API key.
            </small>
          </label>
          <div class="field">
            <label for="tubeshelf-api-key">TubeShelf API key</label>
            <div class="api-key-row">
              <input
                id="tubeshelf-api-key"
                type="password"
                autocomplete="off"
                spellcheck="false"
                bind:value={tubeshelfApiKeyInput}
                placeholder={tubeshelfHasApiKey ? 'Saved - paste a new key to replace it' : 'tsk_...'}
                disabled={tubeshelfKeySaving}
              />
              <button
                type="button"
                class="btn ghost"
                on:click={() => saveTubeShelfApiKey()}
                disabled={tubeshelfKeySaving || !tubeshelfApiKeyInput.trim()}
              >
                {tubeshelfKeySaving ? 'Saving…' : tubeshelfHasApiKey ? 'Replace key' : 'Save key'}
              </button>
              {#if tubeshelfHasApiKey}
                <button
                  type="button"
                  class="btn ghost"
                  on:click={() => saveTubeShelfApiKey({ clear: true })}
                  disabled={tubeshelfKeySaving}
                >
                  Remove
                </button>
              {/if}
            </div>
            <small class="helper">
              {#if tubeshelfHasApiKey}
                <span class="badge success">Key saved</span>
              {:else}
                <span class="badge">No key</span>
              {/if}
              Create one in TubeShelf under Account Settings &rarr; API Keys. It's only sent to the
              endpoint above and is never shown again here.
            </small>
          </div>
          {#if isAdmin}
          <label class="toggle">
            <div>
              <strong>Replace canonical list on pull</strong>
              <small>If disabled, only missing channels are added.</small>
            </div>
            <input type="checkbox" bind:checked={tubeshelfSync.replace} />
          </label>
          {/if}
          <label class="toggle">
            <div>
              <strong>Sync watched videos</strong>
              <small>
                Keep which videos you've watched in step, both ways, on every pull, push, and automatic
                sync. Only the watched state syncs (no timestamps), and it only ever adds - nothing
                gets un-watched. Failed syncs are retried and caught up automatically.
              </small>
              {#if tubeshelfWatchedHint}<small class="watched-status" class:is-error={tubeshelfScheduler?.lastWatchedSync?.status === 'error'}>{tubeshelfWatchedHint}</small>{/if}
            </div>
            <input type="checkbox" bind:checked={connectorConfig.tubeshelf.syncWatched} />
          </label>
          {#if isAdmin}
          <label class="toggle">
            <div>
              <strong>Prune remote on push</strong>
              <small>Remove channels from TubeShelf that are not in SubRelay.</small>
            </div>
            <input type="checkbox" bind:checked={tubeshelfSync.prune} />
          </label>
          {/if}
        </div>

        <div class="section-actions">
          <button
            type="button"
            class="btn primary"
            on:click={runTubeShelfPull}
            disabled={pullRunning || pushRunning || !connectorConfig.tubeshelf.enabled || !availability.tubeshelf}
          >
            {pullRunning ? 'Pulling…' : 'Pull from TubeShelf'}
          </button>
          <button
            type="button"
            class="btn ghost"
            on:click={runTubeShelfPush}
            disabled={pushRunning || pullRunning || !connectorConfig.tubeshelf.enabled || !availability.tubeshelf}
          >
            {pushRunning ? 'Pushing…' : 'Push to TubeShelf'}
          </button>
        </div>
      {/if}
    {/if}
  </div>
{/if}

{#if pullResult}
  <div class="card">
    <span>{pullSource === 'tubeshelf' ? 'TubeShelf pull result' : 'Invidious pull result'}</span>
    <h3>Diff summary</h3>
    <div class="list">
      <div class="list-item">
        <div class="list-item__meta">
          <strong>Changes</strong>
          <small>
            +{pullResult?.diff?.summary?.added ?? 0}
            · ~{pullResult?.diff?.summary?.updated ?? 0}
            · -{pullResult?.diff?.summary?.removed ?? 0}
            · ={pullResult?.diff?.summary?.unchanged ?? 0}
          </small>
        </div>
        <span class="badge success">Imported</span>
      </div>
      {#if pullResult?.watched}
        <div class="list-item">
          <div class="list-item__meta">
            <strong>Watched videos</strong>
            <small>{pullResult.watched.pulledNew} new from TubeShelf · {pullResult.watched.pushed} sent to TubeShelf · {pullResult.watched.total} total</small>
          </div>
        </div>
      {/if}
    </div>
    {#if pullResult?.warnings?.length}
      <div class="helper">Warnings: {pullResult.warnings.join(' · ')}</div>
    {/if}
  </div>
{/if}

{#if pushResult}
  <div class="card">
    <span>{pushSource === 'tubeshelf' ? 'TubeShelf push result' : 'Invidious push result'}</span>
    <h3>Sync summary</h3>
    <div class="list">
      <div class="list-item">
        <div class="list-item__meta">
          <strong>Changes</strong>
          <small>
            +{pushResult?.added ?? 0}
            · -{pushResult?.removed ?? 0}
            · failures {pushResult?.failed ?? 0}
          </small>
        </div>
        <span class="badge success">Synced</span>
      </div>
      {#if pushResult?.watched}
        <div class="list-item">
          <div class="list-item__meta">
            <strong>Watched videos</strong>
            <small>{pushResult.watched.pulledNew} new from TubeShelf · {pushResult.watched.pushed} sent to TubeShelf · {pushResult.watched.total} total</small>
          </div>
        </div>
      {/if}
    </div>
    {#if pushResult?.warnings?.length}
      <div class="helper">Warnings: {pushResult.warnings.join(' · ')}</div>
    {/if}
  </div>
{/if}

<style>
  .api-key-row {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }

  .api-key-row input {
    flex: 1 1 220px;
    min-width: 0;
  }

  .watched-status {
    display: block;
    margin-top: 4px;
    opacity: 0.85;
  }

  .watched-status.is-error {
    color: var(--danger, #e5484d);
  }
</style>
