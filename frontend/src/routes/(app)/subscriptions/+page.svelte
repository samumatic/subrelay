<script>
  import { env as publicEnv } from '$env/dynamic/public';
  import { onMount } from 'svelte';

  const apiBase = publicEnv.PUBLIC_API_BASE_URL || '/relay';

  let subscriptions = [];
  let loading = true;
  let message = '';
  let error = '';
  let search = '';
  let historyError = '';
  let versions = [];
  let historyLoading = true;
  let selectedVersion = null;
  let versionLoading = false;
  let restoring = false;

  let newChannel = '';
  let newTitle = '';
  let adding = false;

  let editId = null;
  let editTitle = '';
  let editChannel = '';
  let saving = false;
  let brokenAvatars = {};

  const loadSubscriptions = async () => {
    loading = true;
    error = '';
    try {
      const res = await fetch(`${apiBase}/api/subscriptions`);
      if (!res.ok) {
        throw new Error(`Load failed with ${res.status}`);
      }
      const payload = await res.json();
      subscriptions = payload?.subscriptions ?? [];
    } catch (err) {
      error = err?.message || 'Failed to load subscriptions.';
    } finally {
      loading = false;
    }
  };

  const loadHistory = async () => {
    historyLoading = true;
    historyError = '';
    try {
      const res = await fetch(`${apiBase}/api/subscriptions/history`);
      if (!res.ok) {
        throw new Error(`History failed with ${res.status}`);
      }
      const payload = await res.json();
      versions = payload?.versions ?? [];
    } catch (err) {
      historyError = err?.message || 'Failed to load history.';
    } finally {
      historyLoading = false;
    }
  };

  const normalizeChannelInput = (value) => {
    const trimmed = value.trim();
    if (!trimmed) return '';
    if (!trimmed.includes('http')) return trimmed;

    try {
      const parsed = new URL(trimmed);
      const parts = parsed.pathname.split('/').filter(Boolean);
      if (parts[0] === 'channel' && parts[1]) return parts[1];
      if (parts[0] === '@' && parts[1]) return `@${parts[1]}`;
      if (parts[0]?.startsWith('@')) return parts[0];
      if (parts[0] === 'user' && parts[1]) return parts[1];
      if (parts[0] === 'c' && parts[1]) return parts[1];
      return trimmed;
    } catch {
      return trimmed;
    }
  };

  const addSubscription = async () => {
    const channelId = normalizeChannelInput(newChannel);
    if (!channelId) {
      error = 'Channel ID or URL is required.';
      return;
    }

    adding = true;
    error = '';
    message = '';
    try {
      const res = await fetch(`${apiBase}/api/subscriptions`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          channelId,
          title: newTitle.trim() || channelId,
          source: 'manual'
        })
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to add subscription.');
      }
      await Promise.all([loadSubscriptions(), loadHistory()]);
      newChannel = '';
      newTitle = '';
      message = 'Subscription added.';
    } catch (err) {
      error = err?.message || 'Failed to add subscription.';
    } finally {
      adding = false;
    }
  };

  const startEdit = (item) => {
    editId = item.id;
    editTitle = item.title;
    editChannel = item.channelId;
  };

  const cancelEdit = () => {
    editId = null;
    editTitle = '';
    editChannel = '';
  };

  const saveEdit = async () => {
    if (!editId) return;
    const channelId = normalizeChannelInput(editChannel);
    if (!channelId) {
      error = 'Channel ID or URL is required.';
      return;
    }

    saving = true;
    error = '';
    message = '';
    try {
      const res = await fetch(`${apiBase}/api/subscriptions/${editId}`, {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          channelId,
          title: editTitle.trim()
        })
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to update subscription.');
      }
      await Promise.all([loadSubscriptions(), loadHistory()]);
      cancelEdit();
      message = 'Subscription updated.';
    } catch (err) {
      error = err?.message || 'Failed to update subscription.';
    } finally {
      saving = false;
    }
  };

  const removeSubscription = async (item) => {
    if (!confirm(`Remove ${item.title}?`)) return;
    error = '';
    message = '';
    try {
      const res = await fetch(`${apiBase}/api/subscriptions/${item.id}`, {
        method: 'DELETE'
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to remove subscription.');
      }
      await Promise.all([loadSubscriptions(), loadHistory()]);
      message = 'Subscription removed.';
    } catch (err) {
      error = err?.message || 'Failed to remove subscription.';
    }
  };

  const viewVersion = async (versionId) => {
    versionLoading = true;
    historyError = '';
    try {
      const res = await fetch(`${apiBase}/api/subscriptions/history/${versionId}`);
      if (!res.ok) {
        const payload = await res.json().catch(() => ({}));
        throw new Error(payload?.error || `Version load failed with ${res.status}`);
      }
      const payload = await res.json();
      selectedVersion = payload;
    } catch (err) {
      historyError = err?.message || 'Failed to load version details.';
    } finally {
      versionLoading = false;
    }
  };

  const restoreVersion = async (version) => {
    if (!version?.id) return;
    const confirmed = confirm(
      `Restore subscriptions from ${new Date(version.createdAt).toLocaleString()} (${version.subscriptionCount} items)?`
    );
    if (!confirmed) return;

    restoring = true;
    historyError = '';
    message = '';
    error = '';
    try {
      const res = await fetch(`${apiBase}/api/subscriptions/restore`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ versionId: version.id })
      });
      const payload = await res.json();
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to restore subscriptions.');
      }
      message = `Restored ${payload.subscriptionCount} subscriptions from version #${payload.restoredVersionId}.`;
      await Promise.all([loadSubscriptions(), loadHistory()]);
      await viewVersion(version.id);
    } catch (err) {
      historyError = err?.message || 'Failed to restore subscriptions.';
    } finally {
      restoring = false;
    }
  };

  const openThreeWeeksAgo = async () => {
    if (!versions.length) return;
    const target = Date.now() - 21 * 24 * 60 * 60 * 1000;
    let best = versions[0];
    let bestDistance = Math.abs(new Date(best.createdAt).getTime() - target);
    for (const version of versions) {
      const distance = Math.abs(new Date(version.createdAt).getTime() - target);
      if (distance < bestDistance) {
        best = version;
        bestDistance = distance;
      }
    }
    await viewVersion(best.id);
  };

  const avatarUrl = (channelId) => `https://unavatar.io/youtube/${encodeURIComponent(channelId)}?fallback=false`;

  const markBrokenAvatar = (id) => {
    brokenAvatars = { ...brokenAvatars, [id]: true };
  };

  const displayName = (sub) => sub.title?.trim() || sub.channelId;

  const initials = (value) => (value || '?').trim().slice(0, 1).toUpperCase();

  const formatUpdatedAt = (value) => {
    if (!value) return 'Unknown update time';
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return 'Unknown update time';
    return `Updated ${date.toLocaleDateString()} ${date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}`;
  };

  const renderUpdateLabel = (entry) => {
    const beforeTitle = entry?.before?.title?.trim() || entry?.before?.channelId || 'Unknown';
    const afterTitle = entry?.after?.title?.trim() || entry?.after?.channelId || 'Unknown';
    if (beforeTitle === afterTitle) {
      return `${beforeTitle} (metadata changed)`;
    }
    return `${beforeTitle} -> ${afterTitle}`;
  };

  $: filtered = subscriptions.filter((sub) => {
    const query = search.trim().toLowerCase();
    if (!query) return true;
    return (
      sub.title?.toLowerCase().includes(query) ||
      sub.channelId?.toLowerCase().includes(query) ||
      sub.source?.toLowerCase().includes(query)
    );
  });

  onMount(async () => {
    await Promise.all([loadSubscriptions(), loadHistory()]);
  });
</script>

<div class="section-header">
  <div>
    <h1>Subscriptions</h1>
    <p>This list is the canonical source of truth for every downstream sync.</p>
  </div>
  <div class="section-actions">
    <button type="button" class="btn ghost" on:click={loadSubscriptions} disabled={loading}>
      Refresh
    </button>
  </div>
</div>

{#if message}
  <div class="notice notice--success">{message}</div>
{/if}
{#if error}
  <div class="notice">{error}</div>
{/if}

<div class="grid-2">
  <div class="card">
    <span>Add channel</span>
    <h3>New subscription</h3>
    <div class="form-grid">
      <label class="field">
        Channel URL or ID
        <input
          type="text"
          placeholder="https://www.youtube.com/channel/..."
          bind:value={newChannel}
        />
      </label>
      <label class="field">
        Display name
        <input type="text" placeholder="Optional title" bind:value={newTitle} />
      </label>
    </div>
    <button type="button" class="btn primary" on:click={addSubscription} disabled={adding}>
      {adding ? 'Adding…' : 'Add subscription'}
    </button>
  </div>
  <div class="card">
    <span>Search</span>
    <h3>Filter your list</h3>
    <label class="field">
      Search
      <input type="text" placeholder="Search title, channel, or source" bind:value={search} />
    </label>
    <div class="list">
      <div class="list-item">
        <div class="list-item__meta">
          <strong>{filtered.length}</strong>
          <small>subscriptions shown</small>
        </div>
        <span class="badge secondary">Live</span>
      </div>
    </div>
  </div>
</div>

<div class="card">
  <div class="section-header">
    <div>
      <h2>Library</h2>
      <p>Edit, update, or remove channels in your canonical list.</p>
    </div>
  </div>

  {#if loading}
    <div class="list">
      <div class="list-item">
        <div class="list-item__meta">
          <strong>Loading subscriptions…</strong>
          <small>Pulling the current source of truth.</small>
        </div>
      </div>
    </div>
  {:else if filtered.length === 0}
    <div class="list">
      <div class="list-item">
        <div class="list-item__meta">
          <strong>No subscriptions yet.</strong>
          <small>Add your first channel to start syncing.</small>
        </div>
      </div>
    </div>
  {:else}
    <div class="subscription-grid">
      {#each filtered as sub}
        <div class="subscription-card">
          {#if editId === sub.id}
            <div class="form-grid">
              <label class="field">
                Title
                <input type="text" bind:value={editTitle} />
              </label>
              <label class="field">
                Channel ID / URL
                <input type="text" bind:value={editChannel} />
              </label>
            </div>
            <div class="subscription-actions">
              <button type="button" class="btn primary" on:click={saveEdit} disabled={saving}>
                {saving ? 'Saving…' : 'Save'}
              </button>
              <button type="button" class="btn ghost" on:click={cancelEdit} disabled={saving}>
                Cancel
              </button>
              <button type="button" class="btn muted quick-delete" on:click={() => removeSubscription(sub)} disabled={saving}>
                Delete
              </button>
            </div>
          {:else}
            <div class="subscription-row">
              <div class="subscription-row__lead">
                {#if brokenAvatars[sub.id]}
                  <div class="subscription-avatar subscription-avatar--fallback" aria-hidden="true">
                    {initials(displayName(sub))}
                  </div>
                {:else}
                  <img
                    class="subscription-avatar"
                    src={avatarUrl(sub.channelId)}
                    alt={`${displayName(sub)} profile`}
                    loading="lazy"
                    decoding="async"
                    on:error={() => markBrokenAvatar(sub.id)}
                  />
                {/if}
                <div class="subscription-meta">
                  <strong>{displayName(sub)}</strong>
                  <small>{sub.channelId}</small>
                  <small>{sub.source || 'manual'} · {formatUpdatedAt(sub.updatedAt)}</small>
                </div>
              </div>
              <button
                type="button"
                class="btn muted quick-delete"
                on:click={() => removeSubscription(sub)}
                aria-label={`Delete ${displayName(sub)}`}
                title="Delete"
              >
                Delete
              </button>
            </div>
            <div class="subscription-actions">
              <button type="button" class="btn ghost" on:click={() => startEdit(sub)}>
                Edit
              </button>
            </div>
          {/if}
        </div>
      {/each}
    </div>
  {/if}
</div>

<div class="card">
  <div class="section-header">
    <div>
      <h2>History & Restore</h2>
      <p>Review older snapshots, compare changes, and restore previous states.</p>
    </div>
    <div class="section-actions">
      <button type="button" class="btn ghost" on:click={loadHistory} disabled={historyLoading || restoring}>
        {historyLoading ? 'Loading…' : 'Refresh history'}
      </button>
      <button type="button" class="btn muted" on:click={openThreeWeeksAgo} disabled={!versions.length || versionLoading}>
        Find ~3 weeks ago
      </button>
    </div>
  </div>

  {#if historyError}
    <div class="notice">{historyError}</div>
  {/if}

  {#if historyLoading}
    <div class="list">
      <div class="list-item">
        <div class="list-item__meta">
          <strong>Loading history…</strong>
          <small>Fetching subscription snapshots.</small>
        </div>
      </div>
    </div>
  {:else if versions.length === 0}
    <div class="list">
      <div class="list-item">
        <div class="list-item__meta">
          <strong>No history yet.</strong>
          <small>The first snapshot appears after your next subscription change.</small>
        </div>
      </div>
    </div>
  {:else}
    <div class="list">
      {#each versions as version}
        <div class="list-item">
          <div class="list-item__meta">
            <strong>Version #{version.id}</strong>
            <small>{new Date(version.createdAt).toLocaleString()} · {version.subscriptionCount} subscriptions</small>
          </div>
          <div class="version-actions">
            <button
              type="button"
              class="btn ghost"
              on:click={() => viewVersion(version.id)}
              disabled={versionLoading}
            >
              Compare
            </button>
            <button
              type="button"
              class="btn muted"
              on:click={() => restoreVersion(version)}
              disabled={restoring}
            >
              Restore
            </button>
          </div>
        </div>
      {/each}
    </div>
  {/if}
</div>

{#if selectedVersion}
  <div class="card">
    <div class="section-header">
      <div>
        <h2>Change Preview</h2>
        <p>
          Compared current list to version #{selectedVersion.version?.id}
          from {new Date(selectedVersion.version?.createdAt).toLocaleString()}.
        </p>
      </div>
      <span class="badge secondary">{selectedVersion.version?.subscriptionCount ?? 0} subs in snapshot</span>
    </div>

    <div class="grid-3">
      <div class="stat">
        <span>Will Add</span>
        <strong>{selectedVersion.diff?.summary?.added ?? 0}</strong>
      </div>
      <div class="stat">
        <span>Will Update</span>
        <strong>{selectedVersion.diff?.summary?.updated ?? 0}</strong>
      </div>
      <div class="stat">
        <span>Will Remove</span>
        <strong>{selectedVersion.diff?.summary?.removed ?? 0}</strong>
      </div>
    </div>

    <div class="grid-2">
      <div class="list">
        <div class="list-item">
          <div class="list-item__meta">
            <strong>Additions</strong>
            <small>{(selectedVersion.diff?.added ?? []).slice(0, 8).map((it) => it.title || it.channelId).join(' · ') || 'None'}</small>
          </div>
        </div>
      </div>
      <div class="list">
        <div class="list-item">
          <div class="list-item__meta">
            <strong>Updates</strong>
            <small>
              {(selectedVersion.diff?.updated ?? [])
                .slice(0, 8)
                .map((it) => renderUpdateLabel(it))
                .join(' · ') || 'None'}
            </small>
          </div>
        </div>
      </div>
      <div class="list">
        <div class="list-item">
          <div class="list-item__meta">
            <strong>Removals</strong>
            <small>{(selectedVersion.diff?.removed ?? []).slice(0, 8).map((it) => it.title || it.channelId).join(' · ') || 'None'}</small>
          </div>
        </div>
      </div>
    </div>
  </div>
{/if}
