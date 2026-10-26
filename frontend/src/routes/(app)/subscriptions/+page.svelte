<script>
  import { browser } from '$app/environment';
  import { env as publicEnv } from '$env/dynamic/public';
  import { onMount } from 'svelte';

  const apiBase = publicEnv.PUBLIC_API_BASE_URL || '/relay';

  const COMMON_SOURCES = ['manual', 'youtube', 'opml', 'newpipe', 'invidious', 'tubeshelf', 'import'];
  const PAGE_SIZES = [10, 25, 50, 100];
  const VIEW_PREFS_STORAGE_KEY = 'subrelay:channels-view-prefs';
  const UNGROUPED = '__ungrouped__';

  let subscriptions = [];
  let versions = [];
  let selectedVersion = null;

  let loading = true;
  let historyLoading = true;
  let versionLoading = false;
  let restoringVersionId = null;

  let error = '';
  let historyError = '';
  let message = '';

  let search = '';
  let sourceFilter = 'all';
  let groupFilter = 'all';
  let selectedOnly = false;
  let sortBy = 'updatedAt';
  let sortDir = 'desc';
  let page = 1;
  let pageSize = 25;
  let density = 'comfortable';

  let addChannel = '';
  let addTitle = '';
  let addSource = 'manual';
  let addGroups = '';
  let adding = false;

  let editId = null;
  let editTitle = '';
  let editChannel = '';
  let editSource = 'manual';
  let editGroups = '';
  let savingId = null;
  let deletingId = null;

  let selectedIds = new Set();
  let bulkSource = 'manual';
  let bulkGroup = '';
  let bulkBusy = false;

  let brokenAvatars = {};
  let diffTab = 'added';
  let addPanelOpen = false;
  let filtersPanelOpen = false;
  let toolsPanelOpen = false;
  let historyPanelOpen = false;
  let groupsPanelOpen = false;
  let groupBusy = '';
  let bulkPanelOpen = false;
  let searchInputEl;
  let topActionsMenuEl;
  let viewPrefsLoaded = false;

  const normalizeChannelInput = (value) => {
    const trimmed = (value || '').trim();
    if (!trimmed) return '';
    if (!trimmed.toLowerCase().includes('http')) return trimmed;

    try {
      const parsed = new URL(trimmed);
      const parts = parsed.pathname.split('/').filter(Boolean);
      if (parts[0] === 'channel' && parts[1]) return parts[1];
      if (parts[0]?.startsWith('@')) return parts[0];
      if (parts[0] === 'user' && parts[1]) return parts[1];
      if (parts[0] === 'c' && parts[1]) return parts[1];
      return trimmed;
    } catch {
      return trimmed;
    }
  };

  const normalizeSource = (value) => (value || '').trim() || 'manual';

  // Groups are entered as a comma-separated list; the backend normalizes
  // whitespace and dedupes case-insensitively.
  const parseGroupInput = (value) =>
    (value || '')
      .split(',')
      .map((item) => item.trim())
      .filter(Boolean);

  const hasGroup = (sub, name) =>
    (sub?.groups || []).some((group) => group.toLowerCase() === (name || '').toLowerCase());

  const setSuccess = (text) => {
    message = text;
    error = '';
  };

  const setError = (text) => {
    error = text;
    if (text) {
      message = '';
    }
  };

  const sanitizeSelection = (rows = subscriptions) => {
    const valid = new Set(rows.map((item) => item.id));
    let changed = false;
    const next = new Set();
    for (const id of selectedIds) {
      if (valid.has(id)) {
        next.add(id);
      } else {
        changed = true;
      }
    }
    if (changed) {
      selectedIds = next;
    }
  };

  const loadSubscriptions = async () => {
    loading = true;
    setError('');
    try {
      const res = await fetch(`${apiBase}/api/subscriptions`);
      if (!res.ok) {
        const payload = await res.json().catch(() => ({}));
        throw new Error(payload?.error || `Load failed with ${res.status}`);
      }
      const payload = await res.json();
      subscriptions = payload?.subscriptions ?? [];
      sanitizeSelection(subscriptions);
      if (page > totalPages) page = totalPages;
    } catch (err) {
      setError(err?.message || 'Failed to load subscriptions.');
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
        const payload = await res.json().catch(() => ({}));
        throw new Error(payload?.error || `History failed with ${res.status}`);
      }
      const payload = await res.json();
      versions = payload?.versions ?? [];
    } catch (err) {
      historyError = err?.message || 'Failed to load history.';
    } finally {
      historyLoading = false;
    }
  };

  const refreshAll = async () => {
    await Promise.all([loadSubscriptions(), loadHistory()]);
  };

  const addSubscription = async () => {
    const channelId = normalizeChannelInput(addChannel);
    if (!channelId) {
      setError('Channel ID or URL is required.');
      return;
    }

    adding = true;
    setError('');
    message = '';
    try {
      const res = await fetch(`${apiBase}/api/subscriptions`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          channelId,
          title: (addTitle || '').trim() || channelId,
          groups: parseGroupInput(addGroups),
          source: normalizeSource(addSource)
        })
      });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to add subscription.');
      }
      addChannel = '';
      addTitle = '';
      addSource = 'manual';
      addGroups = '';
      addPanelOpen = false;
      await Promise.all([loadSubscriptions(), loadHistory()]);
      setSuccess(`Added ${payload?.subscription?.title || channelId}.`);
    } catch (err) {
      setError(err?.message || 'Failed to add subscription.');
    } finally {
      adding = false;
    }
  };

  const startEdit = (item) => {
    editId = item.id;
    editTitle = item.title || '';
    editChannel = item.channelId || '';
    editSource = normalizeSource(item.source);
    editGroups = (item.groups || []).join(', ');
  };

  const cancelEdit = () => {
    editId = null;
    editTitle = '';
    editChannel = '';
    editSource = 'manual';
    editGroups = '';
  };

  const saveEdit = async () => {
    if (!editId) return;
    const channelId = normalizeChannelInput(editChannel);
    if (!channelId) {
      setError('Channel ID or URL is required.');
      return;
    }

    savingId = editId;
    setError('');
    message = '';
    try {
      const res = await fetch(`${apiBase}/api/subscriptions/${editId}`, {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          title: (editTitle || '').trim() || channelId,
          channelId,
          source: normalizeSource(editSource),
          groups: parseGroupInput(editGroups)
        })
      });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to update subscription.');
      }
      const name = subscriptions.find((sub) => sub.id === editId)?.title || channelId;
      cancelEdit();
      await Promise.all([loadSubscriptions(), loadHistory()]);
      setSuccess(`Updated ${name}.`);
    } catch (err) {
      setError(err?.message || 'Failed to update subscription.');
    } finally {
      savingId = null;
    }
  };

  const removeSubscription = async (item) => {
    if (!item?.id) return;
    if (!confirm(`Remove ${displayName(item)} from the canonical list?`)) return;

    deletingId = item.id;
    setError('');
    message = '';
    try {
      const res = await fetch(`${apiBase}/api/subscriptions/${item.id}`, { method: 'DELETE' });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to remove subscription.');
      }
      if (editId === item.id) {
        cancelEdit();
      }
      toggleRowSelection(item.id, false);
      await Promise.all([loadSubscriptions(), loadHistory()]);
      setSuccess(`Removed ${displayName(item)}.`);
    } catch (err) {
      setError(err?.message || 'Failed to remove subscription.');
    } finally {
      deletingId = null;
    }
  };

  const toggleRowSelection = (id, checked) => {
    const next = new Set(selectedIds);
    if (checked) {
      next.add(id);
    } else {
      next.delete(id);
    }
    selectedIds = next;
  };

  const clearSelection = () => {
    selectedIds = new Set();
  };

  const togglePageSelection = () => {
    const shouldSelect = !allPageSelected;
    const next = new Set(selectedIds);
    for (const sub of pagedSubscriptions) {
      if (shouldSelect) next.add(sub.id);
      else next.delete(sub.id);
    }
    selectedIds = next;
  };

  const toggleFilteredSelection = () => {
    const shouldSelect = !allFilteredSelected;
    const next = new Set(selectedIds);
    for (const sub of sortedSubscriptions) {
      if (shouldSelect) next.add(sub.id);
      else next.delete(sub.id);
    }
    selectedIds = next;
  };

  const bulkApplySource = async () => {
    if (!selectedRows.length) return;
    const source = normalizeSource(bulkSource);
    if (!confirm(`Set source to \"${source}\" for ${selectedRows.length} selected channels?`)) return;

    bulkBusy = true;
    setError('');
    message = '';
    let successCount = 0;
    let failed = 0;

    try {
      // Sequential updates avoid lost writes because each PATCH persists the full list.
      for (const row of selectedRows) {
        const res = await fetch(`${apiBase}/api/subscriptions/${row.id}`, {
          method: 'PATCH',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ source })
        });
        if (res.ok) {
          successCount += 1;
        } else {
          failed += 1;
        }
      }
      await Promise.all([loadSubscriptions(), loadHistory()]);
      if (failed) {
        setError(`Updated ${successCount} rows, ${failed} failed.`);
      } else {
        setSuccess(`Updated source for ${successCount} subscriptions.`);
      }
    } catch (err) {
      setError(err?.message || 'Failed to apply bulk source update.');
    } finally {
      bulkBusy = false;
    }
  };

  const bulkDelete = async () => {
    if (!selectedRows.length) return;
    if (!confirm(`Delete ${selectedRows.length} selected subscriptions? This cannot be undone except via snapshot restore.`)) {
      return;
    }

    bulkBusy = true;
    setError('');
    message = '';
    let successCount = 0;
    let failed = 0;

    try {
      // Sequential deletes avoid races in the server save path.
      for (const row of selectedRows) {
        const res = await fetch(`${apiBase}/api/subscriptions/${row.id}`, { method: 'DELETE' });
        if (res.ok) {
          successCount += 1;
        } else {
          failed += 1;
        }
      }
      clearSelection();
      await Promise.all([loadSubscriptions(), loadHistory()]);
      if (failed) {
        setError(`Deleted ${successCount} rows, ${failed} failed.`);
      } else {
        setSuccess(`Deleted ${successCount} subscriptions.`);
      }
    } catch (err) {
      setError(err?.message || 'Failed to delete selected subscriptions.');
    } finally {
      bulkBusy = false;
    }
  };

  const runGroupAction = async (body, successText) => {
    groupBusy = body.action;
    setError('');
    message = '';
    try {
      const res = await fetch(`${apiBase}/api/subscriptions/groups`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body)
      });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to update groups.');
      }
      await Promise.all([loadSubscriptions(), loadHistory()]);
      setSuccess(successText(payload?.changed ?? 0));
      return true;
    } catch (err) {
      setError(err?.message || 'Failed to update groups.');
      return false;
    } finally {
      groupBusy = '';
    }
  };

  const bulkGroupAction = async (action) => {
    const group = (bulkGroup || '').trim();
    if (!group) {
      setError('Enter a group name first.');
      return;
    }
    if (!selectedRows.length) return;
    await runGroupAction({ action, group, ids: selectedRows.map((row) => row.id) }, (changed) =>
      action === 'add'
        ? `Added ${changed} channel${changed === 1 ? '' : 's'} to ${group}.`
        : `Removed ${changed} channel${changed === 1 ? '' : 's'} from ${group}.`
    );
  };

  const renameGroup = async (group) => {
    const next = prompt(`Rename "${group.name}" to:`, group.name)?.trim();
    if (!next || next === group.name) return;
    const ok = await runGroupAction({ action: 'rename', group: group.name, newName: next }, () => `Renamed ${group.name} to ${next}.`);
    if (ok && groupFilter.toLowerCase() === group.name.toLowerCase()) {
      groupFilter = next;
    }
  };

  const deleteGroup = async (group) => {
    if (!confirm(`Delete the group "${group.name}"? Its ${group.count} channel${group.count === 1 ? '' : 's'} stay subscribed; only the grouping is removed.`)) {
      return;
    }
    const ok = await runGroupAction({ action: 'delete', group: group.name }, () => `Deleted group ${group.name}.`);
    if (ok && groupFilter.toLowerCase() === group.name.toLowerCase()) {
      groupFilter = 'all';
    }
  };

  const setGroupFilterValue = (value) => {
    groupFilter = value;
    page = 1;
  };

  // FreeTube profiles / OPML-with-folders are rendered by the backend so the
  // same exports are available to API-key clients via /api/sync/subscriptions.
  const downloadServerExport = async (shape, group = '') => {
    setError('');
    try {
      const params = new URLSearchParams({ shape });
      if (group) params.set('group', group);
      const res = await fetch(`${apiBase}/api/sync/subscriptions?${params}`);
      if (!res.ok) {
        const payload = await res.json().catch(() => ({}));
        throw new Error(payload?.error || 'Export failed.');
      }
      const disposition = res.headers.get('content-disposition') || '';
      const fileName = /filename="([^"]+)"/.exec(disposition)?.[1] || `subrelay-${shape}`;
      const blob = await res.blob();
      const url = URL.createObjectURL(blob);
      const link = document.createElement('a');
      link.href = url;
      link.download = fileName;
      document.body.appendChild(link);
      link.click();
      link.remove();
      URL.revokeObjectURL(url);
    } catch (err) {
      setError(err?.message || 'Export failed.');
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
      diffTab = firstAvailableDiffTab(payload?.diff);
      historyPanelOpen = true;
    } catch (err) {
      historyError = err?.message || 'Failed to load version details.';
    } finally {
      versionLoading = false;
    }
  };

  const restoreVersion = async (version) => {
    if (!version?.id) return;
    const when = formatDateTime(version.createdAt);
    const count = version.subscriptionCount ?? 0;
    if (!confirm(`Restore snapshot #${version.id} from ${when} (${count} subscriptions)?`)) return;

    restoringVersionId = version.id;
    historyError = '';
    setError('');
    message = '';
    try {
      const res = await fetch(`${apiBase}/api/subscriptions/restore`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ versionId: version.id })
      });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload?.error || 'Failed to restore subscriptions.');
      }
      await Promise.all([loadSubscriptions(), loadHistory()]);
      await viewVersion(version.id);
      setSuccess(
        `Restored ${payload?.subscriptionCount ?? count} subscriptions from snapshot #${payload?.restoredVersionId ?? version.id}.`
      );
    } catch (err) {
      historyError = err?.message || 'Failed to restore subscriptions.';
    } finally {
      restoringVersionId = null;
    }
  };

  const openNearestHistory = async (days) => {
    if (!versions.length) return;
    const target = Date.now() - days * 24 * 60 * 60 * 1000;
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

  const firstAvailableDiffTab = (diff) => {
    if (diff?.added?.length) return 'added';
    if (diff?.updated?.length) return 'updated';
    if (diff?.removed?.length) return 'removed';
    return 'unchanged';
  };

  const exportRows = (rows, format = 'json') => {
    const items = rows.map((row) => ({
      id: row.id,
      title: row.title,
      channelId: row.channelId,
      source: row.source,
      groups: row.groups || [],
      updatedAt: row.updatedAt
    }));

    const stamp = new Date().toISOString().replace(/[:.]/g, '-');
    if (format === 'csv') {
      const header = ['id', 'title', 'channelId', 'source', 'groups', 'updatedAt'];
      const lines = [header.join(',')];
      for (const item of items) {
        lines.push(
          [item.id, item.title, item.channelId, item.source, item.groups.join('; '), item.updatedAt]
            .map((value) => csvCell(value))
            .join(',')
        );
      }
      downloadText(`subscriptions-${stamp}.csv`, lines.join('\n'), 'text/csv;charset=utf-8');
      return;
    }

    downloadText(
      `subscriptions-${stamp}.json`,
      JSON.stringify({ exportedAt: new Date().toISOString(), subscriptions: items }, null, 2),
      'application/json;charset=utf-8'
    );
  };

  const csvCell = (value) => {
    let text = String(value ?? '');
    // Neutralise spreadsheet formula injection.
    if (/^[=+\-@\t\r]/.test(text)) text = `'${text}`;
    if (!/[",\r\n]/.test(text)) return text;
    return `"${text.replaceAll('"', '""')}"`;
  };

  const downloadText = (filename, text, mime) => {
    const blob = new Blob([text], { type: mime });
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = filename;
    document.body.appendChild(link);
    link.click();
    link.remove();
    URL.revokeObjectURL(url);
  };

  const copyText = async (value, label = 'Value') => {
    try {
      await navigator.clipboard.writeText(value);
      setSuccess(`${label} copied.`);
    } catch {
      setError(`Failed to copy ${label.toLowerCase()}.`);
    }
  };

  const avatarUrl = (channelId) => `/avatar/youtube/${encodeURIComponent(channelId || '')}`;

  const markBrokenAvatar = (id) => {
    brokenAvatars = { ...brokenAvatars, [id]: true };
  };

  const displayName = (sub) => (sub?.title || '').trim() || sub?.channelId || 'Untitled';

  const initials = (value) => (value || '?').trim().slice(0, 2).toUpperCase() || '?';

  const formatDateTime = (value) => {
    if (!value) return 'Unknown';
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return 'Unknown';
    return date.toLocaleString();
  };

  const formatShortDate = (value) => {
    if (!value) return 'Unknown';
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return 'Unknown';
    return `${date.toLocaleDateString()} ${date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}`;
  };

  const sourceTone = (source) => {
    const value = (source || '').toLowerCase();
    if (['manual'].includes(value)) return 'source-pill source-pill--manual';
    if (['youtube', 'opml', 'newpipe', 'import'].includes(value)) return 'source-pill source-pill--import';
    if (['invidious', 'tubeshelf'].includes(value)) return 'source-pill source-pill--connector';
    return 'source-pill';
  };

  const channelUrl = (channelId) => {
    const id = (channelId || '').trim();
    if (!id) return 'https://www.youtube.com';
    if (id.startsWith('@')) return `https://www.youtube.com/${id}`;
    return `https://www.youtube.com/channel/${id}`;
  };

  const sortComparator = (a, b, sortBy, sortDir) => {
    const direction = sortDir === 'asc' ? 1 : -1;
    const aName = displayName(a).toLowerCase();
    const bName = displayName(b).toLowerCase();
    const aSource = (a.source || '').toLowerCase();
    const bSource = (b.source || '').toLowerCase();
    const aChannel = (a.channelId || '').toLowerCase();
    const bChannel = (b.channelId || '').toLowerCase();
    const aUpdated = new Date(a.updatedAt || 0).getTime() || 0;
    const bUpdated = new Date(b.updatedAt || 0).getTime() || 0;

    let result = 0;
    switch (sortBy) {
      case 'title':
        result = aName.localeCompare(bName);
        break;
      case 'channelId':
        result = aChannel.localeCompare(bChannel);
        break;
      case 'source':
        result = aSource.localeCompare(bSource) || aName.localeCompare(bName);
        break;
      case 'updatedAt':
      default:
        result = aUpdated - bUpdated;
        if (result === 0) result = aName.localeCompare(bName);
        break;
    }
    return result * direction;
  };

  const sortSubscriptions = (items, by, dir) =>
    [...items].sort((a, b) => sortComparator(a, b, by, dir));

  const showSampleNames = (items = [], mapper = (it) => displayName(it)) =>
    items
      .slice(0, 8)
      .map((item) => mapper(item))
      .filter(Boolean)
      .join(' | ') || 'None';

  const renderUpdateLabel = (entry) => {
    const beforeTitle = displayName(entry?.before);
    const afterTitle = displayName(entry?.after);
    if (beforeTitle === afterTitle) return `${beforeTitle} (metadata changed)`;
    return `${beforeTitle} -> ${afterTitle}`;
  };

  const sortLabel = (value) => {
    if (value === 'updatedAt') return 'Updated';
    if (value === 'channelId') return 'Channel ID';
    if (value === 'source') return 'Source';
    return 'Title';
  };

  const onSearchInput = () => {
    page = 1;
  };

  const onFilterChange = () => {
    page = 1;
  };

  const clearSearch = () => {
    if (!search) return;
    search = '';
    page = 1;
  };

  const closeAllPanels = () => {
    addPanelOpen = false;
    filtersPanelOpen = false;
    toolsPanelOpen = false;
    historyPanelOpen = false;
    groupsPanelOpen = false;
    if (topActionsMenuEl) topActionsMenuEl.open = false;
  };

  const closeAllDetailsMenus = () => {
    if (!browser) return;
    if (topActionsMenuEl) topActionsMenuEl.open = false;
    document.querySelectorAll('.row-menu[open]').forEach((el) => {
      el.open = false;
    });
    document.querySelectorAll('.footer-picker[open]').forEach((el) => {
      el.open = false;
    });
  };

  const togglePanel = (panel) => {
    const nextState =
      panel === 'add'
        ? !addPanelOpen
        : panel === 'filters'
          ? !filtersPanelOpen
          : panel === 'tools'
            ? !toolsPanelOpen
            : panel === 'groups'
              ? !groupsPanelOpen
              : !historyPanelOpen;
    closeAllPanels();
    if (nextState) {
      if (panel === 'add') {
        addPanelOpen = true;
        // Adding while viewing a group files the new channel into it.
        if (!addGroups && groupFilter !== 'all' && groupFilter !== UNGROUPED) addGroups = groupFilter;
      }
      if (panel === 'groups') groupsPanelOpen = true;
      if (panel === 'filters') filtersPanelOpen = true;
      if (panel === 'tools') toolsPanelOpen = true;
      if (panel === 'history') historyPanelOpen = true;
    }
    closeAllDetailsMenus();
  };

  const setSourceFilterValue = (value) => {
    sourceFilter = value;
    page = 1;
  };

  const toggleSelectedOnly = () => {
    selectedOnly = !selectedOnly;
    page = 1;
  };

  const goToPage = (nextPage) => {
    page = Math.min(Math.max(nextPage, 1), totalPages);
  };

  const resetViewControls = () => {
    search = '';
    sourceFilter = 'all';
    groupFilter = 'all';
    selectedOnly = false;
    sortBy = 'updatedAt';
    sortDir = 'desc';
    pageSize = 25;
    density = 'comfortable';
    page = 1;
  };

  const focusSearch = () => {
    if (searchInputEl) {
      searchInputEl.focus();
      searchInputEl.select?.();
    }
  };

  const handleGlobalKeydown = (event) => {
    const target = event.target;
    const isFormField =
      target instanceof HTMLElement &&
      (target.closest('input, textarea, select, [contenteditable=\"true\"]') !== null || target.isContentEditable);

    if (event.key === 'Escape') {
      closeAllPanels();
      closeAllDetailsMenus();
      return;
    }

    if (event.key === '/' && !event.metaKey && !event.ctrlKey && !event.altKey && !isFormField) {
      event.preventDefault();
      focusSearch();
    }
  };

  const handleGlobalClick = (event) => {
    if (!browser) return;
    const target = event.target;
    if (!(target instanceof HTMLElement)) return;

    if (!target.closest('.top-actions-menu') && topActionsMenuEl) {
      topActionsMenuEl.open = false;
    }
    if (!target.closest('.row-menu')) {
      document.querySelectorAll('.row-menu[open]').forEach((el) => {
        el.open = false;
      });
    }
    if (!target.closest('.footer-picker')) {
      document.querySelectorAll('.footer-picker[open]').forEach((el) => {
        el.open = false;
      });
    }
  };

  const runTopMenuAction = async (fn) => {
    closeAllPanels();
    closeAllDetailsMenus();
    await fn();
  };

  $: sourceOptions = Array.from(
    new Set([...COMMON_SOURCES, ...subscriptions.map((sub) => normalizeSource(sub.source))])
  )
    .filter(Boolean)
    .sort((a, b) => a.localeCompare(b));

  $: query = search.trim().toLowerCase();

  $: groupSummaries = (() => {
    const byKey = new Map();
    for (const sub of subscriptions) {
      for (const name of sub.groups || []) {
        const key = name.toLowerCase();
        const entry = byKey.get(key);
        if (entry) entry.count += 1;
        else byKey.set(key, { name, count: 1 });
      }
    }
    return [...byKey.values()].sort((a, b) => a.name.localeCompare(b.name));
  })();
  $: ungroupedCount = subscriptions.filter((sub) => !(sub.groups || []).length).length;
  $: if (
    groupFilter !== 'all' &&
    groupFilter !== UNGROUPED &&
    !loading &&
    !groupSummaries.some((group) => group.name.toLowerCase() === groupFilter.toLowerCase())
  ) {
    groupFilter = 'all';
  }

  $: filteredSubscriptions = subscriptions.filter((sub) => {
    const matchesSearch =
      !query ||
      displayName(sub).toLowerCase().includes(query) ||
      (sub.channelId || '').toLowerCase().includes(query) ||
      (sub.source || '').toLowerCase().includes(query) ||
      (sub.groups || []).some((group) => group.toLowerCase().includes(query));
    const matchesSource = sourceFilter === 'all' || normalizeSource(sub.source) === sourceFilter;
    const matchesGroup =
      groupFilter === 'all' ||
      (groupFilter === UNGROUPED ? !(sub.groups || []).length : hasGroup(sub, groupFilter));
    const matchesSelection = !selectedOnly || selectedIds.has(sub.id);
    return matchesSearch && matchesSource && matchesGroup && matchesSelection;
  });

  $: sortedSubscriptions = sortSubscriptions(filteredSubscriptions, sortBy, sortDir);
  $: totalPages = Math.max(1, Math.ceil(sortedSubscriptions.length / pageSize));
  $: pageOptions = Array.from({ length: totalPages }, (_, index) => index + 1);
  $: page = Math.min(page, totalPages);
  $: page = Math.max(1, page);
  $: pageStart = (page - 1) * pageSize;
  $: pagedSubscriptions = sortedSubscriptions.slice(pageStart, pageStart + pageSize);

  $: selectedRows = subscriptions.filter((sub) => selectedIds.has(sub.id));
  $: selectedCount = selectedRows.length;
  $: selectedFilteredCount = sortedSubscriptions.filter((sub) => selectedIds.has(sub.id)).length;

  $: allPageSelected = pagedSubscriptions.length > 0 && pagedSubscriptions.every((sub) => selectedIds.has(sub.id));
  $: allFilteredSelected = sortedSubscriptions.length > 0 && sortedSubscriptions.every((sub) => selectedIds.has(sub.id));

  $: stats = {
    total: subscriptions.length,
    filtered: filteredSubscriptions.length,
    selected: selectedCount,
    sources: new Set(subscriptions.map((sub) => normalizeSource(sub.source))).size,
    versions: versions.length
  };

  $: hasActiveViewFilters =
    !!query ||
    sourceFilter !== 'all' ||
    groupFilter !== 'all' ||
    selectedOnly ||
    sortBy !== 'updatedAt' ||
    sortDir !== 'desc' ||
    pageSize !== 25 ||
    density !== 'comfortable';

  $: hasFilterConstraint = !!query || sourceFilter !== 'all' || groupFilter !== 'all' || selectedOnly;

  $: activeFilterCount =
    Number(!!query) +
    Number(sourceFilter !== 'all') +
    Number(groupFilter !== 'all') +
    Number(selectedOnly) +
    Number(sortBy !== 'updatedAt' || sortDir !== 'desc') +
    Number(pageSize !== 25) +
    Number(density !== 'comfortable');

  $: hasRowData = pagedSubscriptions.length > 0;

  $: showPaginationControls = totalPages > 1 && filteredSubscriptions.length > 0;

  $: hasAnySubscriptions = subscriptions.length > 0;

  $: listHeaderStatusText =
    loading
      ? 'Loading your canonical subscriptions...'
      : !hasAnySubscriptions
        ? 'No channels yet'
        : filteredSubscriptions.length === 0
          ? hasActiveViewFilters
            ? 'No channels match the current view'
            : 'No channels available'
          : `Showing ${Math.min(pageStart + 1, filteredSubscriptions.length)}-${Math.min(pageStart + pageSize, filteredSubscriptions.length)} of ${filteredSubscriptions.length}`
            + (filteredSubscriptions.length !== subscriptions.length ? ` (from ${subscriptions.length} total)` : '');

  $: headerStatItems = [
    { key: 'total', label: 'total', value: stats.total, always: true },
    { key: 'shown', label: 'shown', value: stats.filtered, always: hasFilterConstraint },
    { key: 'selected', label: 'selected', value: stats.selected, always: stats.selected > 0 || selectedOnly },
    { key: 'snapshots', label: 'snapshots', value: stats.versions, always: true }
  ].filter((item) => item.always);

  $: activeDiffItems = (() => {
    const diff = selectedVersion?.diff;
    if (!diff) return [];
    if (diffTab === 'added') return diff.added ?? [];
    if (diffTab === 'removed') return diff.removed ?? [];
    if (diffTab === 'updated') return diff.updated ?? [];
    return diff.unchangedSample ?? [];
  })();

  onMount(async () => {
    if (browser) {
      try {
        const raw = localStorage.getItem(VIEW_PREFS_STORAGE_KEY);
        if (raw) {
          const prefs = JSON.parse(raw);
          if (['updatedAt', 'title', 'channelId', 'source'].includes(prefs?.sortBy)) sortBy = prefs.sortBy;
          if (['asc', 'desc'].includes(prefs?.sortDir)) sortDir = prefs.sortDir;
          if (PAGE_SIZES.includes(prefs?.pageSize)) pageSize = prefs.pageSize;
          if (['comfortable', 'compact'].includes(prefs?.density)) density = prefs.density;
        }
      } catch {
        // Ignore malformed local view preferences and continue with defaults.
      } finally {
        viewPrefsLoaded = true;
      }
    }

    await Promise.all([loadSubscriptions(), loadHistory()]);
  });

  $: if (browser && viewPrefsLoaded) {
    localStorage.setItem(
      VIEW_PREFS_STORAGE_KEY,
      JSON.stringify({
        sortBy,
        sortDir,
        pageSize,
        density
      })
    );
  }
</script>

<svelte:window on:keydown={handleGlobalKeydown} on:click={handleGlobalClick} />

<div class="channels-page">
  <header class="channels-header">
    <div class="channels-header__title">
      <span class="header-kicker">Subscriptions</span>
      <h1>Channels</h1>
      <p>The canonical list for sync, imports, and connector output. The channel list stays front-and-center; everything else is tucked into tools.</p>
    </div>
    <div class="channels-header__stats" aria-label="Channel list stats">
      {#each headerStatItems as item (item.key)}
        <span><strong>{item.value}</strong> {item.label}</span>
      {/each}
    </div>
  </header>

  {#if message}
    <div class="notice notice--success" role="status" aria-live="polite">{message}</div>
  {/if}
  {#if error}
    <div class="notice" role="alert">{error}</div>
  {/if}

  <section class="channel-shell card">
    <div class="channel-shell__topbar">
      <label class="search-bar" aria-label="Search channels">
        <span class="search-bar__icon" aria-hidden="true">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
            <circle cx="11" cy="11" r="6.5"></circle>
            <path d="M16.2 16.2L21 21"></path>
          </svg>
        </span>
        <input
          type="text"
          placeholder="Search channels"
          bind:value={search}
          bind:this={searchInputEl}
          on:input={onSearchInput}
        />
        {#if !search}
          <span class="search-bar__shortcut" aria-hidden="true">/</span>
        {/if}
        {#if search}
          <button type="button" class="search-bar__clear" on:click|preventDefault={clearSearch}>
            Clear
          </button>
        {/if}
      </label>

      <div class="topbar-controls">
        <button
          type="button"
          class="pill-btn"
          class:is-active={addPanelOpen}
          aria-pressed={addPanelOpen}
          on:click={() => togglePanel('add')}
        >
          Add
        </button>
        <button
          type="button"
          class="pill-btn"
          class:is-active={filtersPanelOpen}
          aria-pressed={filtersPanelOpen}
          on:click={() => togglePanel('filters')}
        >
          Filters
          {#if activeFilterCount > 0}
            <span class="pill-btn__badge">{activeFilterCount}</span>
          {/if}
        </button>
        <details class="top-actions-menu" bind:this={topActionsMenuEl}>
          <summary class="pill-btn" class:is-active={toolsPanelOpen || historyPanelOpen}>More</summary>
          <div class="top-actions-menu__panel">
            <div class="top-actions-menu__section">
              <small>Panels</small>
              <button type="button" on:click={() => togglePanel('tools')}>
                {toolsPanelOpen ? 'Hide tools panel' : 'Open tools panel'}
              </button>
              <button type="button" on:click={() => togglePanel('groups')}>
                {groupsPanelOpen ? 'Hide groups panel' : 'Open groups panel'}
              </button>
              <button type="button" on:click={() => togglePanel('history')}>
                {historyPanelOpen ? 'Hide history panel' : 'Open history panel'}
              </button>
            </div>
            <div class="top-actions-menu__section">
              <small>Quick actions</small>
              <button
                type="button"
                on:click={() => runTopMenuAction(refreshAll)}
                disabled={loading || historyLoading || bulkBusy}
              >
                {loading || historyLoading ? 'Refreshing...' : 'Refresh all'}
              </button>
              <button
                type="button"
                on:click={() =>
                  runTopMenuAction(async () => {
                    exportRows(sortedSubscriptions, 'csv');
                  })}
                disabled={!sortedSubscriptions.length}
              >
                Export filtered CSV
              </button>
              <button
                type="button"
                on:click={() =>
                  runTopMenuAction(async () => {
                    exportRows(sortedSubscriptions, 'json');
                  })}
                disabled={!sortedSubscriptions.length}
              >
                Export filtered JSON
              </button>
            </div>
            <div class="top-actions-menu__section">
              <small>Navigate</small>
              <a href="/imports" on:click={closeAllDetailsMenus}>Imports</a>
              <a href="/connectors" on:click={closeAllDetailsMenus}>Connectors</a>
            </div>
          </div>
        </details>
      </div>
    </div>

    <datalist id="channel-group-options">
      {#each groupSummaries as group (group.name)}
        <option value={group.name}></option>
      {/each}
    </datalist>

    {#if hasAnySubscriptions}
      <nav class="group-strip" aria-label="Channel groups">
        <button
          type="button"
          class="group-chip"
          class:is-active={groupFilter === 'all'}
          aria-pressed={groupFilter === 'all'}
          on:click={() => setGroupFilterValue('all')}
        >
          All <span>{subscriptions.length}</span>
        </button>
        {#each groupSummaries as group (group.name)}
          <button
            type="button"
            class="group-chip"
            class:is-active={groupFilter.toLowerCase() === group.name.toLowerCase()}
            aria-pressed={groupFilter.toLowerCase() === group.name.toLowerCase()}
            on:click={() => setGroupFilterValue(group.name)}
          >
            {group.name} <span>{group.count}</span>
          </button>
        {/each}
        {#if groupSummaries.length}
          <button
            type="button"
            class="group-chip"
            class:is-active={groupFilter === UNGROUPED}
            aria-pressed={groupFilter === UNGROUPED}
            on:click={() => setGroupFilterValue(UNGROUPED)}
          >
            Ungrouped <span>{ungroupedCount}</span>
          </button>
        {:else}
          <small class="group-strip__hint">
            No groups yet. Select channels and use "Add to group", or import FreeTube profiles, TubeShelf lists, or NewPipe channel groups.
          </small>
        {/if}
        <button type="button" class="mini-ghost group-strip__manage" on:click={() => togglePanel('groups')}>
          {groupsPanelOpen ? 'Hide groups' : 'Manage groups'}
        </button>
      </nav>
    {/if}

    {#if hasActiveViewFilters}
      <div class="active-view-bar" aria-label="Active view filters">
        <div class="active-view-bar__chips">
          {#if search}
            <button type="button" class="active-view-chip" on:click={clearSearch}>Search: \"{search}\"</button>
          {/if}
          {#if sourceFilter !== 'all'}
            <button type="button" class="active-view-chip" on:click={() => setSourceFilterValue('all')}>
              Source: {sourceFilter}
            </button>
          {/if}
          {#if groupFilter !== 'all'}
            <button type="button" class="active-view-chip" on:click={() => setGroupFilterValue('all')}>
              Group: {groupFilter === UNGROUPED ? 'Ungrouped' : groupFilter}
            </button>
          {/if}
          {#if selectedOnly}
            <button type="button" class="active-view-chip" on:click={toggleSelectedOnly}>Selected only</button>
          {/if}
          {#if sortBy !== 'updatedAt' || sortDir !== 'desc'}
            <button
              type="button"
              class="active-view-chip"
              on:click={() => {
                sortBy = 'updatedAt';
                sortDir = 'desc';
                page = 1;
              }}
            >
              Sort: {sortLabel(sortBy)} {sortDir === 'desc' ? 'Desc' : 'Asc'}
            </button>
          {/if}
          {#if pageSize !== 25}
            <button type="button" class="active-view-chip" on:click={() => ((pageSize = 25), (page = 1))}>
              Page size: {pageSize}
            </button>
          {/if}
          {#if density !== 'comfortable'}
            <button type="button" class="active-view-chip" on:click={() => (density = 'comfortable')}>
              Density: {density}
            </button>
          {/if}
        </div>
        <button type="button" class="mini-ghost" on:click={resetViewControls}>Reset view</button>
      </div>
    {/if}

    {#if addPanelOpen}
      <section class="utility-panel" aria-label="Add channel panel">
        <div class="utility-panel__header">
          <div>
            <h2>Add channel</h2>
            <p>Add a YouTube channel URL/ID and tag its source.</p>
          </div>
          <button type="button" class="mini-ghost" on:click={closeAllPanels}>Close</button>
        </div>
        <div class="utility-panel__body utility-panel__body--grid4">
          <label class="field utility-field utility-field--wide">
            Channel URL or ID
            <input
              type="text"
              placeholder="https://www.youtube.com/channel/... or @creator"
              bind:value={addChannel}
              on:keydown={(event) => event.key === 'Enter' && !adding && addSubscription()}
            />
          </label>
          <label class="field utility-field">
            Display name
            <input
              type="text"
              placeholder="Optional title override"
              bind:value={addTitle}
              on:keydown={(event) => event.key === 'Enter' && !adding && addSubscription()}
            />
          </label>
          <label class="field utility-field">
            Groups
            <input
              type="text"
              placeholder="Optional, comma-separated"
              list="channel-group-options"
              bind:value={addGroups}
              on:keydown={(event) => event.key === 'Enter' && !adding && addSubscription()}
            />
          </label>
          <label class="field utility-field utility-field--narrow">
            Source
            <select bind:value={addSource}>
              {#each sourceOptions as source}
                <option value={source}>{source}</option>
              {/each}
            </select>
          </label>
          <div class="utility-field utility-field--action">
            <button type="button" class="btn primary" on:click={addSubscription} disabled={adding}>
              {adding ? 'Adding...' : 'Add channel'}
            </button>
          </div>
        </div>
      </section>
    {/if}

    {#if filtersPanelOpen}
      <section class="utility-panel" aria-label="Filters and view options">
        <div class="utility-panel__header">
          <div>
            <h2>Filters and view</h2>
            <p>Hide advanced controls here so the channel list stays clean.</p>
          </div>
          <button type="button" class="mini-ghost" on:click={closeAllPanels}>Close</button>
        </div>
        <div class="utility-panel__body utility-panel__body--grid6">
          <label class="field utility-field utility-field--wide">
            Search
            <input type="text" placeholder="Title, channel ID, source" bind:value={search} on:input={onSearchInput} />
          </label>
          <label class="field utility-field">
            Source filter
            <select bind:value={sourceFilter} on:change={onFilterChange}>
              <option value="all">All sources</option>
              {#each sourceOptions as source}
                <option value={source}>{source}</option>
              {/each}
            </select>
          </label>
          <label class="field utility-field">
            Group
            <select bind:value={groupFilter} on:change={onFilterChange}>
              <option value="all">All groups</option>
              {#each groupSummaries as group (group.name)}
                <option value={group.name}>{group.name} ({group.count})</option>
              {/each}
              <option value={UNGROUPED}>Ungrouped ({ungroupedCount})</option>
            </select>
          </label>
          <label class="field utility-field">
            Sort by
            <select bind:value={sortBy} on:change={onFilterChange}>
              <option value="updatedAt">Updated</option>
              <option value="title">Title</option>
              <option value="channelId">Channel ID</option>
              <option value="source">Source</option>
            </select>
          </label>
          <label class="field utility-field">
            Direction
            <select bind:value={sortDir} on:change={onFilterChange}>
              <option value="desc">Descending</option>
              <option value="asc">Ascending</option>
            </select>
          </label>
          <label class="field utility-field">
            Page size
            <select bind:value={pageSize} on:change={onFilterChange}>
              {#each PAGE_SIZES as size}
                <option value={size}>{size} rows</option>
              {/each}
            </select>
          </label>
          <label class="field utility-field">
            Density
            <select bind:value={density}>
              <option value="comfortable">Comfortable</option>
              <option value="compact">Compact</option>
            </select>
          </label>
        </div>
        <div class="utility-panel__footer">
          <button type="button" class="mini-ghost" on:click={toggleFilteredSelection} disabled={!sortedSubscriptions.length}>
            {allFilteredSelected ? 'Unselect filtered' : 'Select filtered'}
          </button>
          <button type="button" class="mini-ghost" on:click={() => goToPage(1)} disabled={page === 1}>Go to first page</button>
          <button type="button" class="mini-ghost" on:click={() => (selectedOnly = false)} disabled={!selectedOnly}>Show all rows</button>
        </div>
      </section>
    {/if}

    {#if toolsPanelOpen}
      <section class="utility-panel" aria-label="Library tools">
        <div class="utility-panel__header">
          <div>
            <h2>Tools</h2>
            <p>Refresh, export, and jump to import/connectors workflows.</p>
          </div>
          <button type="button" class="mini-ghost" on:click={closeAllPanels}>Close</button>
        </div>
        <div class="tools-grid">
          <button type="button" class="tool-tile" on:click={refreshAll} disabled={loading || historyLoading || bulkBusy}>
            <strong>{loading || historyLoading ? 'Refreshing...' : 'Refresh all'}</strong>
            <small>Reload channels and snapshots</small>
          </button>
          <button type="button" class="tool-tile" on:click={() => exportRows(sortedSubscriptions, 'csv')} disabled={!sortedSubscriptions.length}>
            <strong>Export filtered CSV</strong>
            <small>{sortedSubscriptions.length} rows in current view</small>
          </button>
          <button type="button" class="tool-tile" on:click={() => exportRows(sortedSubscriptions, 'json')} disabled={!sortedSubscriptions.length}>
            <strong>Export filtered JSON</strong>
            <small>Canonical payload snapshot</small>
          </button>
          <button type="button" class="tool-tile" on:click={() => exportRows(selectedRows.length ? selectedRows : sortedSubscriptions, 'json')} disabled={!sortedSubscriptions.length}>
            <strong>{selectedRows.length ? 'Export selected JSON' : 'Export current JSON'}</strong>
            <small>{selectedRows.length ? `${selectedRows.length} selected rows` : 'No selection active'}</small>
          </button>
          <a class="tool-tile tool-tile--link" href="/imports">
            <strong>Open imports</strong>
            <small>YouTube / OPML / NewPipe imports</small>
          </a>
          <a class="tool-tile tool-tile--link" href="/connectors">
            <strong>Open connectors</strong>
            <small>Invidious / TubeShelf sync sources</small>
          </a>
        </div>
      </section>
    {/if}

    {#if groupsPanelOpen}
      <section class="utility-panel" aria-label="Channel groups">
        <div class="utility-panel__header">
          <div>
            <h2>Channel groups</h2>
            <p>
              Groups travel with your channels: TubeShelf lists, FreeTube profiles, NewPipe channel groups, and OPML
              folders all import as groups, and export back out as FreeTube profiles or OPML folders.
            </p>
          </div>
          <button type="button" class="mini-ghost" on:click={closeAllPanels}>Close</button>
        </div>

        <div class="group-exports">
          <button type="button" class="tool-tile" on:click={() => downloadServerExport('freetube')} disabled={!hasAnySubscriptions}>
            <strong>Export FreeTube profiles</strong>
            <small>Every group becomes a FreeTube profile. Import in FreeTube under Settings &rarr; Data Settings &rarr; Import Subscriptions.</small>
          </button>
          <button type="button" class="tool-tile" on:click={() => downloadServerExport('opml')} disabled={!hasAnySubscriptions}>
            <strong>Export OPML with folders</strong>
            <small>One folder per group, for RSS readers and apps that understand OPML folders.</small>
          </button>
        </div>

        {#if !groupSummaries.length}
          <div class="empty-state compact">
            <strong>No groups yet</strong>
            <small>
              Select channels in the list below and use "Add to group", set groups while editing a channel, or import a
              FreeTube profile export, TubeShelf lists, a NewPipe backup ZIP, or an OPML file with folders.
            </small>
          </div>
        {:else}
          <div class="group-manage-list">
            {#each groupSummaries as group (group.name)}
              <div class="group-manage-row">
                <button type="button" class="group-manage-row__name" on:click={() => setGroupFilterValue(group.name)}>
                  <strong>{group.name}</strong>
                  <small>{group.count} channel{group.count === 1 ? '' : 's'}</small>
                </button>
                <div class="group-manage-row__actions">
                  <button type="button" class="mini-ghost" on:click={() => downloadServerExport('freetube', group.name)}>FreeTube</button>
                  <button type="button" class="mini-ghost" on:click={() => downloadServerExport('opml', group.name)}>OPML</button>
                  <button type="button" class="mini-ghost" on:click={() => renameGroup(group)} disabled={!!groupBusy}>Rename</button>
                  <button type="button" class="mini-ghost danger" on:click={() => deleteGroup(group)} disabled={!!groupBusy}>Delete</button>
                </div>
              </div>
            {/each}
          </div>
          <p class="helper">
            Tip: TubeShelf imports into one list at a time, so use the per-group OPML export and pick the matching list
            in TubeShelf's import dialog.
          </p>
        {/if}
      </section>
    {/if}

    {#if historyPanelOpen}
      <section class="utility-panel utility-panel--history" aria-label="Snapshots and restore">
        <div class="utility-panel__header">
          <div>
            <h2>Snapshots and restore</h2>
            <p>Compare history and restore the canonical list when needed.</p>
          </div>
          <div class="history-inline-actions">
            <button type="button" class="mini-ghost" on:click={loadHistory} disabled={historyLoading || !!restoringVersionId}>
              {historyLoading ? 'Loading...' : 'Refresh'}
            </button>
            <button type="button" class="mini-ghost" on:click={() => openNearestHistory(21)} disabled={!versions.length || versionLoading}>
              Find ~3 weeks ago
            </button>
            <button type="button" class="mini-ghost" on:click={closeAllPanels}>Close</button>
          </div>
        </div>

        {#if historyError}
          <div class="notice">{historyError}</div>
        {/if}

        <div class="history-layout">
          <div class="snapshot-column">
            {#if historyLoading}
              <div class="empty-state compact">
                <strong>Loading snapshots...</strong>
                <small>Fetching restore points.</small>
              </div>
            {:else if !versions.length}
              <div class="empty-state compact">
                <strong>No snapshots yet</strong>
                <small>A snapshot appears after a subscription save/delete/import.</small>
              </div>
            {:else}
              <div class="snapshot-stack">
                {#each versions as version}
                  <article class="snapshot-item" class:is-active={selectedVersion?.version?.id === version.id}>
                    <div class="snapshot-item__meta">
                      <strong>Snapshot #{version.id}</strong>
                      <small>{formatDateTime(version.createdAt)}</small>
                      <small>{version.subscriptionCount} subscriptions</small>
                    </div>
                    <div class="snapshot-item__actions">
                      <button type="button" class="mini-ghost" on:click={() => viewVersion(version.id)} disabled={versionLoading}>
                        {selectedVersion?.version?.id === version.id && versionLoading ? 'Loading...' : 'Compare'}
                      </button>
                      <button type="button" class="mini-ghost danger" on:click={() => restoreVersion(version)} disabled={restoringVersionId === version.id}>
                        {restoringVersionId === version.id ? 'Restoring...' : 'Restore'}
                      </button>
                    </div>
                  </article>
                {/each}
              </div>
            {/if}
          </div>

          <div class="compare-column">
            {#if !selectedVersion}
              <div class="empty-state compact">
                <strong>No snapshot selected</strong>
                <small>Select a snapshot and click Compare to preview adds, updates, and removals.</small>
              </div>
            {:else}
              <div class="compare-card">
                <div class="compare-card__head">
                  <div>
                    <strong>Snapshot #{selectedVersion.version?.id}</strong>
                    <small>{formatDateTime(selectedVersion.version?.createdAt)}</small>
                  </div>
                  <button
                    type="button"
                    class="mini-ghost danger"
                    on:click={() => restoreVersion(selectedVersion.version)}
                    disabled={restoringVersionId === selectedVersion.version?.id}
                  >
                    {restoringVersionId === selectedVersion.version?.id ? 'Restoring...' : 'Restore snapshot'}
                  </button>
                </div>

                <div class="compare-stats">
                  <div><span>Before</span><strong>{selectedVersion.diff?.summary?.totalBefore ?? 0}</strong></div>
                  <div><span>After</span><strong>{selectedVersion.diff?.summary?.totalAfter ?? 0}</strong></div>
                  <div class="accent-add"><span>Add</span><strong>{selectedVersion.diff?.summary?.added ?? 0}</strong></div>
                  <div class="accent-update"><span>Update</span><strong>{selectedVersion.diff?.summary?.updated ?? 0}</strong></div>
                  <div class="accent-remove"><span>Remove</span><strong>{selectedVersion.diff?.summary?.removed ?? 0}</strong></div>
                  <div><span>Unchanged</span><strong>{selectedVersion.diff?.summary?.unchanged ?? 0}</strong></div>
                </div>

                <div class="diff-tabs">
                  <button type="button" class:active={diffTab === 'added'} on:click={() => (diffTab = 'added')}>
                    Added ({selectedVersion.diff?.added?.length ?? 0})
                  </button>
                  <button type="button" class:active={diffTab === 'updated'} on:click={() => (diffTab = 'updated')}>
                    Updated ({selectedVersion.diff?.updated?.length ?? 0})
                  </button>
                  <button type="button" class:active={diffTab === 'removed'} on:click={() => (diffTab = 'removed')}>
                    Removed ({selectedVersion.diff?.removed?.length ?? 0})
                  </button>
                  <button type="button" class:active={diffTab === 'unchanged'} on:click={() => (diffTab = 'unchanged')}>
                    Unchanged ({selectedVersion.diff?.unchangedSample?.length ?? 0})
                  </button>
                </div>

                <div class="diff-feed">
                  {#if diffTab === 'updated'}
                    {#if !(selectedVersion.diff?.updated?.length)}
                      <div class="empty-state compact"><small>No metadata updates in this preview.</small></div>
                    {:else}
                      {#each activeDiffItems as item}
                        <div class="diff-row diff-row--stack">
                          <div>
                            <span class="diff-label">Before</span>
                            <strong>{displayName(item.before)}</strong>
                            <small>{item.before?.channelId} | {normalizeSource(item.before?.source)}</small>
                          </div>
                          <div>
                            <span class="diff-label">After</span>
                            <strong>{displayName(item.after)}</strong>
                            <small>{item.after?.channelId} | {normalizeSource(item.after?.source)}</small>
                          </div>
                        </div>
                      {/each}
                    {/if}
                  {:else if diffTab === 'added'}
                    {#if !(selectedVersion.diff?.added?.length)}
                      <div class="empty-state compact"><small>No additions in this preview.</small></div>
                    {:else}
                      {#each activeDiffItems as item}
                        <div class="diff-row">
                          <div>
                            <strong>{displayName(item)}</strong>
                            <small>{item.channelId}</small>
                          </div>
                          <span class={sourceTone(item.source)}>{normalizeSource(item.source)}</span>
                        </div>
                      {/each}
                    {/if}
                  {:else if diffTab === 'removed'}
                    {#if !(selectedVersion.diff?.removed?.length)}
                      <div class="empty-state compact"><small>No removals in this preview.</small></div>
                    {:else}
                      {#each activeDiffItems as item}
                        <div class="diff-row">
                          <div>
                            <strong>{displayName(item)}</strong>
                            <small>{item.channelId}</small>
                          </div>
                          <span class={sourceTone(item.source)}>{normalizeSource(item.source)}</span>
                        </div>
                      {/each}
                    {/if}
                  {:else}
                    {#if !(selectedVersion.diff?.unchangedSample?.length)}
                      <div class="empty-state compact"><small>No unchanged sample available.</small></div>
                    {:else}
                      {#each activeDiffItems as item}
                        <div class="diff-row">
                          <div>
                            <strong>{displayName(item)}</strong>
                            <small>{item.channelId}</small>
                          </div>
                          <span class={sourceTone(item.source)}>{normalizeSource(item.source)}</span>
                        </div>
                      {/each}
                    {/if}
                  {/if}
                </div>
              </div>
            {/if}
          </div>
        </div>
      </section>
    {/if}

    {#if selectedCount > 0}
      <section class="selection-dock" class:is-open={bulkPanelOpen}>
        <div class="selection-dock__row">
          <div class="selection-dock__meta">
            <strong>{selectedCount} selected</strong>
            <small>{selectedFilteredCount} in current view</small>
          </div>
          <div class="selection-dock__actions">
            <button type="button" class="mini-ghost" on:click={() => (bulkPanelOpen = !bulkPanelOpen)}>
              {bulkPanelOpen ? 'Hide bulk actions' : 'Show bulk actions'}
            </button>
            <button type="button" class="mini-ghost" on:click={clearSelection} disabled={bulkBusy}>Clear</button>
          </div>
        </div>
        {#if bulkPanelOpen}
          <div class="selection-dock__panel">
            <label class="field utility-field utility-field--narrow">
              Source tag
              <select bind:value={bulkSource} disabled={bulkBusy}>
                {#each sourceOptions as source}
                  <option value={source}>{source}</option>
                {/each}
              </select>
            </label>
            <button type="button" class="mini-ghost" on:click={bulkApplySource} disabled={bulkBusy}>
              {bulkBusy ? 'Working...' : 'Apply source'}
            </button>
            <label class="field utility-field utility-field--narrow">
              Group
              <input
                type="text"
                placeholder="Group name"
                list="channel-group-options"
                bind:value={bulkGroup}
                disabled={bulkBusy || !!groupBusy}
              />
            </label>
            <button type="button" class="mini-ghost" on:click={() => bulkGroupAction('add')} disabled={bulkBusy || !!groupBusy || !bulkGroup.trim()}>
              {groupBusy === 'add' ? 'Adding...' : 'Add to group'}
            </button>
            <button type="button" class="mini-ghost" on:click={() => bulkGroupAction('remove')} disabled={bulkBusy || !!groupBusy || !bulkGroup.trim()}>
              {groupBusy === 'remove' ? 'Removing...' : 'Remove from group'}
            </button>
            <button type="button" class="mini-ghost" on:click={() => exportRows(selectedRows, 'csv')} disabled={bulkBusy || !selectedRows.length}>
              Export CSV
            </button>
            <button type="button" class="mini-ghost danger" on:click={bulkDelete} disabled={bulkBusy}>
              {bulkBusy ? 'Deleting...' : 'Delete selected'}
            </button>
          </div>
        {/if}
      </section>
    {/if}

    <div class="list-shell">
      <div class="list-shell__header">
        <div>
          <h2>{groupFilter === 'all' ? 'All channels' : groupFilter === UNGROUPED ? 'Ungrouped channels' : groupFilter}</h2>
          <p>
            {listHeaderStatusText}
          </p>
        </div>
        <div class="list-shell__header-actions">
          {#if hasRowData}
            <button type="button" class="mini-ghost" on:click={togglePageSelection}>
              {allPageSelected ? 'Unselect page' : 'Select page'}
            </button>
          {/if}
          {#if hasAnySubscriptions || hasActiveViewFilters}
            <button type="button" class="mini-ghost" on:click={refreshAll} disabled={loading || historyLoading || bulkBusy}>Refresh</button>
          {/if}
        </div>
      </div>

      {#if loading}
        <div class="empty-state">
          <strong>Loading channels...</strong>
          <small>Pulling the canonical list from the backend.</small>
        </div>
      {:else if !subscriptions.length}
        <div class="empty-state empty-state--primary">
          <div class="empty-state__icon" aria-hidden="true">◎</div>
          <strong>No subscriptions yet</strong>
          <small>Start with one channel, or pull in a larger list from imports/connectors. The channel list will become your canonical source of truth.</small>
          <div class="empty-state__actions">
            <button type="button" class="mini-ghost" on:click={() => togglePanel('add')}>Add channel</button>
            <a class="mini-ghost" href="/imports">Open imports</a>
            <a class="mini-ghost" href="/connectors">Open connectors</a>
          </div>
        </div>
      {:else if !filteredSubscriptions.length}
        <div class="empty-state">
          <div class="empty-state__icon" aria-hidden="true">⌕</div>
          <strong>No channels match this view</strong>
          <small>Try a different search term, source chip, or reset the view settings.</small>
          <div class="empty-state__actions">
            <button type="button" class="mini-ghost" on:click={resetViewControls}>Reset view</button>
            {#if search}
              <button type="button" class="mini-ghost" on:click={clearSearch}>Clear search</button>
            {/if}
          </div>
        </div>
      {:else}
        <div class="channel-list" class:is-compact={density === 'compact'}>
          {#each pagedSubscriptions as sub (sub.id)}
            <article class="channel-row" class:is-selected={selectedIds.has(sub.id)} class:is-editing={editId === sub.id}>
              <div class="channel-row__leading">
                <label class="row-select">
                  <input
                    type="checkbox"
                    checked={selectedIds.has(sub.id)}
                    on:change={(event) => toggleRowSelection(sub.id, event.currentTarget.checked)}
                    aria-label={`Select ${displayName(sub)}`}
                  />
                  <span class="row-select__control" aria-hidden="true"></span>
                </label>
                {#if brokenAvatars[sub.id]}
                  <div class="channel-avatar channel-avatar--fallback" aria-hidden="true">{initials(displayName(sub))}</div>
                {:else}
                  <img
                    class="channel-avatar"
                    src={avatarUrl(sub.channelId)}
                    alt={`${displayName(sub)} avatar`}
                    loading="lazy"
                    decoding="async"
                    on:error={() => markBrokenAvatar(sub.id)}
                  />
                {/if}
              </div>

              <div class="channel-row__content">
                {#if editId === sub.id}
                  <div class="channel-editor">
                    <label class="field utility-field utility-field--wide">
                      Channel name
                      <input type="text" bind:value={editTitle} />
                    </label>
                    <label class="field utility-field utility-field--wide">
                      Channel URL or ID
                      <input type="text" bind:value={editChannel} />
                    </label>
                    <label class="field utility-field utility-field--wide">
                      Groups
                      <input type="text" placeholder="Comma-separated, e.g. Music, Tech" list="channel-group-options" bind:value={editGroups} />
                    </label>
                    <label class="field utility-field utility-field--narrow">
                      Source
                      <select bind:value={editSource}>
                        {#each sourceOptions as source}
                          <option value={source}>{source}</option>
                        {/each}
                      </select>
                    </label>
                    <div class="channel-editor__actions">
                      <button type="button" class="mini-ghost" on:click={saveEdit} disabled={savingId === sub.id}>
                        {savingId === sub.id ? 'Saving...' : 'Save'}
                      </button>
                      <button type="button" class="mini-ghost" on:click={cancelEdit} disabled={savingId === sub.id}>Cancel</button>
                      <button
                        type="button"
                        class="mini-ghost danger"
                        on:click={() => removeSubscription(sub)}
                        disabled={savingId === sub.id || deletingId === sub.id}
                      >
                        {deletingId === sub.id ? 'Deleting...' : 'Delete'}
                      </button>
                    </div>
                  </div>
                {:else}
                  <div class="channel-meta">
                    <div class="channel-meta__line1">
                      <strong>{displayName(sub)}</strong>
                    </div>
                    {#if sub.groups?.length}
                      <div class="channel-groups">
                        {#each sub.groups as group}
                          <button type="button" class="channel-group-tag" on:click={() => setGroupFilterValue(group)}>{group}</button>
                        {/each}
                      </div>
                    {/if}
                  </div>
                {/if}
              </div>

              <div class="channel-row__actions">
                {#if editId !== sub.id}
                  <a class="mini-ghost" href={channelUrl(sub.channelId)} target="_blank" rel="noopener noreferrer">Open</a>
                  <details class="row-menu">
                    <summary class="mini-ghost" aria-label={`More actions for ${displayName(sub)}`}>More</summary>
                    <div class="row-menu__panel">
                      <button
                        type="button"
                        on:click={() => {
                          closeAllDetailsMenus();
                          startEdit(sub);
                        }}
                      >
                        Edit channel
                      </button>
                      <button
                        type="button"
                        on:click={() => {
                          closeAllDetailsMenus();
                          copyText(sub.channelId, 'Channel ID');
                        }}
                      >
                        Copy channel ID
                      </button>
                      <button
                        type="button"
                        class="danger"
                        on:click={() => {
                          closeAllDetailsMenus();
                          removeSubscription(sub);
                        }}
                        disabled={deletingId === sub.id}
                      >
                        {deletingId === sub.id ? 'Deleting...' : 'Delete channel'}
                      </button>
                    </div>
                  </details>
                {:else}
                  <span class="row-editing-note">Editing</span>
                {/if}
              </div>
            </article>
          {/each}
        </div>
      {/if}

      <footer class="pagination-strip">
        {#if selectedOnly}
          <div class="pagination-strip__info">
            <span class="subtle-pill">Selected view</span>
          </div>
        {/if}
        {#if hasAnySubscriptions}
          <div class="pagination-strip__controls" aria-label="Pagination controls">
            <details class="footer-picker">
              <summary class="footer-picker__summary" aria-label={`Current page ${page}`}>
                <span class="footer-picker__label">Page</span>
                <span class="footer-picker__value">{page}</span>
              </summary>
              <div class="footer-picker__panel footer-picker__panel--page">
                {#each pageOptions as pageOption}
                  <button
                    type="button"
                    class="footer-picker__option"
                    class:is-active={page === pageOption}
                    aria-pressed={page === pageOption}
                    on:click={() => {
                      goToPage(pageOption);
                      closeAllDetailsMenus();
                    }}
                  >
                    <span>{pageOption}</span>
                    {#if page === pageOption}
                      <em>Current</em>
                    {/if}
                  </button>
                {/each}
              </div>
            </details>

            <details class="footer-picker">
              <summary class="footer-picker__summary" aria-label={`${pageSize} items per page`}>
                <span class="footer-picker__label">Per page</span>
                <span class="footer-picker__value">{pageSize}</span>
              </summary>
              <div class="footer-picker__panel footer-picker__panel--size">
                {#each PAGE_SIZES as size}
                  <button
                    type="button"
                    class="footer-picker__option"
                    class:is-active={pageSize === size}
                    aria-pressed={pageSize === size}
                    on:click={() => {
                      pageSize = size;
                      onFilterChange();
                      closeAllDetailsMenus();
                    }}
                  >
                    <span>{size}</span>
                    {#if pageSize === size}
                      <em>Current</em>
                    {/if}
                  </button>
                {/each}
              </div>
            </details>
          </div>
        {/if}
        {#if showPaginationControls}
          <div class="pagination-strip__actions">
            <button type="button" class="mini-ghost" on:click={() => goToPage(1)} disabled={page === 1}>First</button>
            <button type="button" class="mini-ghost" on:click={() => goToPage(page - 1)} disabled={page === 1}>Prev</button>
            <button type="button" class="mini-ghost" on:click={() => goToPage(page + 1)} disabled={page >= totalPages}>Next</button>
            <button type="button" class="mini-ghost" on:click={() => goToPage(totalPages)} disabled={page >= totalPages}>Last</button>
          </div>
        {/if}
      </footer>
    </div>
  </section>
</div>

<style>
  .channels-page {
    display: grid;
    gap: 16px;
  }

  .channels-header {
    display: flex;
    align-items: flex-end;
    justify-content: space-between;
    gap: 16px;
    flex-wrap: wrap;
  }

  .channels-header__title {
    display: grid;
    gap: 4px;
    max-width: 76ch;
  }

  .header-kicker {
    font-size: 0.74rem;
    text-transform: uppercase;
    letter-spacing: 0.1em;
    color: var(--text-muted);
    font-weight: 700;
  }

  .channels-header h1 {
    font-size: clamp(1.9rem, 2.8vw, 2.4rem);
    line-height: 1.05;
  }

  .channels-header p {
    color: var(--text-muted);
    max-width: 72ch;
  }

  .channels-header__stats {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    justify-content: flex-end;
  }

  .channels-header__stats span {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 8px 12px;
    border-radius: 999px;
    border: 1px solid color-mix(in srgb, var(--border) 80%, transparent);
    background: color-mix(in srgb, var(--surface) 88%, transparent);
    font-size: 0.84rem;
    color: var(--text-muted);
  }

  .channels-header__stats strong {
    color: var(--text);
    font-family: 'Space Grotesk', 'Manrope', sans-serif;
  }

  .channel-shell {
    padding: 14px;
    display: grid;
    gap: 12px;
    background:
      linear-gradient(180deg, color-mix(in srgb, var(--surface) 92%, transparent), color-mix(in srgb, var(--surface-2) 84%, transparent));
    border-radius: 22px;
  }

  .channel-shell__topbar {
    display: grid;
    grid-template-columns: minmax(280px, 1fr) auto;
    gap: 12px;
    align-items: center;
  }

  .search-bar {
    display: flex;
    align-items: center;
    gap: 12px;
    min-height: 52px;
    border-radius: 999px;
    border: 1px solid color-mix(in srgb, var(--border) 85%, transparent);
    background: color-mix(in srgb, var(--surface) 90%, transparent);
    padding: 0 12px 0 10px;
    box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.28);
  }

  .search-bar:focus-within {
    border-color: color-mix(in srgb, #ff3d00 24%, var(--border));
    box-shadow:
      inset 0 1px 0 rgba(255, 255, 255, 0.28),
      0 0 0 3px color-mix(in srgb, #ff3d00 10%, transparent);
  }

  .search-bar__icon {
    width: 34px;
    height: 34px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    border-radius: 999px;
    color: color-mix(in srgb, var(--text) 78%, var(--accent-2));
    background: color-mix(in srgb, var(--surface-2) 72%, transparent);
    border: 1px solid color-mix(in srgb, var(--border) 72%, transparent);
    flex: 0 0 auto;
  }

  .search-bar__icon svg {
    width: 17px;
    height: 17px;
  }

  .search-bar input {
    width: 100%;
    border: none;
    background: transparent;
    color: var(--text);
    font: inherit;
    min-height: 48px;
  }

  .search-bar input:focus {
    outline: none;
  }

  .search-bar__shortcut {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 26px;
    height: 26px;
    border-radius: 8px;
    border: 1px solid color-mix(in srgb, var(--border) 76%, transparent);
    background: color-mix(in srgb, var(--surface-2) 70%, transparent);
    color: var(--text-muted);
    font-size: 0.78rem;
    font-weight: 700;
    line-height: 1;
    flex: 0 0 auto;
  }

  .search-bar__clear {
    border: 1px solid color-mix(in srgb, var(--border) 78%, transparent);
    background: color-mix(in srgb, var(--surface-2) 82%, transparent);
    color: var(--text-muted);
    border-radius: 999px;
    padding: 5px 8px;
    font: inherit;
    font-size: 0.75rem;
    font-weight: 700;
    line-height: 1;
    white-space: nowrap;
  }

  .search-bar__clear:hover {
    background: color-mix(in srgb, var(--surface-2) 95%, transparent);
    color: var(--text);
  }

  .topbar-controls {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: flex-end;
    gap: 8px;
  }

  .pill-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    border: 1px solid color-mix(in srgb, var(--border) 80%, transparent);
    background: color-mix(in srgb, var(--surface) 88%, transparent);
    color: var(--text);
    border-radius: 999px;
    padding: 10px 15px;
    font: inherit;
    font-weight: 600;
    line-height: 1;
    min-height: 46px;
    transition: background 0.16s ease, border-color 0.16s ease, transform 0.16s ease;
  }

  .pill-btn:hover:not(:disabled) {
    transform: translateY(-1px);
    background: color-mix(in srgb, var(--surface-2) 86%, transparent);
  }

  .pill-btn.is-active {
    border-color: color-mix(in srgb, #ff3d00 35%, var(--border));
    background: color-mix(in srgb, #ff3d00 9%, var(--surface));
    box-shadow: 0 0 0 1px color-mix(in srgb, #ff3d00 18%, transparent);
  }

  .pill-btn__badge {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 18px;
    height: 18px;
    border-radius: 999px;
    border: 1px solid color-mix(in srgb, #ff3d00 24%, transparent);
    background: color-mix(in srgb, #ff3d00 10%, transparent);
    color: color-mix(in srgb, var(--text) 88%, #ff3d00);
    font-size: 0.7rem;
    font-weight: 700;
    line-height: 1;
    padding: 0 5px;
  }

  .top-actions-menu {
    position: relative;
  }

  .top-actions-menu > summary {
    list-style: none;
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }

  .top-actions-menu > summary::-webkit-details-marker {
    display: none;
  }

  .top-actions-menu[open] > summary {
    border-color: color-mix(in srgb, #ff3d00 32%, var(--border));
    background: color-mix(in srgb, #ff3d00 9%, var(--surface));
  }

  .top-actions-menu__panel {
    position: absolute;
    right: 0;
    top: calc(100% + 8px);
    z-index: 40;
    width: min(320px, 90vw);
    border-radius: 14px;
    border: 1px solid color-mix(in srgb, var(--border) 86%, transparent);
    background: color-mix(in srgb, var(--surface) 96%, transparent);
    box-shadow: var(--shadow);
    padding: 8px;
    display: grid;
    gap: 6px;
  }

  .top-actions-menu__section {
    display: grid;
    gap: 4px;
    padding: 4px;
    border-radius: 10px;
    background: color-mix(in srgb, var(--surface-2) 55%, transparent);
  }

  .top-actions-menu__section small {
    font-size: 0.68rem;
    text-transform: uppercase;
    letter-spacing: 0.08em;
    color: var(--text-muted);
    font-weight: 700;
    padding: 3px 6px 1px;
  }

  .top-actions-menu__section button,
  .top-actions-menu__section a {
    border: none;
    background: transparent;
    color: var(--text);
    text-align: left;
    font: inherit;
    font-weight: 600;
    font-size: 0.86rem;
    border-radius: 9px;
    padding: 8px 10px;
    text-decoration: none;
  }

  .top-actions-menu__section button:hover:not(:disabled),
  .top-actions-menu__section a:hover {
    background: color-mix(in srgb, var(--surface) 90%, transparent);
  }

  .top-actions-menu__section button:disabled {
    opacity: 0.5;
  }

  .active-view-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
    border-radius: 14px;
    border: 1px solid color-mix(in srgb, var(--border) 78%, transparent);
    background: color-mix(in srgb, var(--surface-2) 62%, transparent);
    padding: 8px;
  }

  .active-view-bar__chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    min-width: 0;
  }

  .active-view-chip {
    border: 1px solid color-mix(in srgb, var(--border) 72%, transparent);
    background: color-mix(in srgb, var(--surface) 88%, transparent);
    color: var(--text);
    border-radius: 999px;
    padding: 6px 10px;
    font: inherit;
    font-size: 0.8rem;
    line-height: 1;
    max-width: min(40ch, 100%);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .active-view-chip:hover {
    background: color-mix(in srgb, var(--surface-2) 86%, transparent);
  }

  .group-strip {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }

  .group-chip {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    border: 1px solid color-mix(in srgb, var(--border) 72%, transparent);
    background: color-mix(in srgb, var(--surface) 88%, transparent);
    color: var(--text);
    border-radius: 999px;
    padding: 6px 12px;
    font: inherit;
    font-size: 0.84rem;
    line-height: 1.1;
    max-width: min(32ch, 100%);
    cursor: pointer;
  }

  .group-chip span {
    color: var(--text-muted);
    font-size: 0.76rem;
  }

  .group-chip:hover {
    background: color-mix(in srgb, var(--surface-2) 86%, transparent);
  }

  .group-chip.is-active {
    border-color: color-mix(in srgb, var(--accent-2) 55%, var(--border));
    background: color-mix(in srgb, var(--accent-2) 14%, var(--surface));
  }

  .group-chip.is-active span {
    color: inherit;
  }

  .group-strip__hint {
    color: var(--text-muted);
    flex: 1 1 280px;
    min-width: 0;
  }

  .group-strip__manage {
    margin-left: auto;
  }

  .group-exports {
    display: grid;
    gap: 10px;
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .group-manage-list {
    display: grid;
    gap: 6px;
  }

  .group-manage-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    flex-wrap: wrap;
    border: 1px solid color-mix(in srgb, var(--border) 78%, transparent);
    border-radius: 12px;
    padding: 8px 10px;
    background: color-mix(in srgb, var(--surface-2) 50%, transparent);
  }

  .group-manage-row__name {
    display: grid;
    gap: 2px;
    text-align: left;
    border: 0;
    background: none;
    color: inherit;
    font: inherit;
    padding: 0;
    cursor: pointer;
    min-width: 0;
  }

  .group-manage-row__name small {
    color: var(--text-muted);
  }

  .group-manage-row__actions {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .channel-groups {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }

  .channel-group-tag {
    border: 1px solid color-mix(in srgb, var(--accent-2) 30%, var(--border));
    background: color-mix(in srgb, var(--accent-2) 8%, transparent);
    color: var(--text);
    border-radius: 999px;
    padding: 2px 8px;
    font: inherit;
    font-size: 0.74rem;
    line-height: 1.3;
    cursor: pointer;
  }

  .channel-group-tag:hover {
    background: color-mix(in srgb, var(--accent-2) 16%, transparent);
  }

  @media (max-width: 700px) {
    .group-exports {
      grid-template-columns: 1fr;
    }
  }

  .utility-panel {
    border: 1px solid color-mix(in srgb, var(--border) 84%, transparent);
    border-radius: 18px;
    background: color-mix(in srgb, var(--surface) 90%, transparent);
    box-shadow: var(--shadow-soft);
    padding: 12px;
    display: grid;
    gap: 10px;
    animation: panel-enter 160ms ease;
  }

  .utility-panel--history {
    gap: 12px;
  }

  @keyframes panel-enter {
    from {
      opacity: 0;
      transform: translateY(-4px);
    }
    to {
      opacity: 1;
      transform: translateY(0);
    }
  }

  .utility-panel__header {
    display: flex;
    gap: 10px;
    justify-content: space-between;
    align-items: flex-start;
    flex-wrap: wrap;
  }

  .utility-panel__header h2 {
    font-size: 1.12rem;
    margin: 0;
  }

  .utility-panel__header p {
    color: var(--text-muted);
    margin-top: 2px;
    font-size: 0.9rem;
  }

  .utility-panel__body {
    display: grid;
    gap: 10px;
    align-items: end;
  }

  .utility-panel__body--grid4 {
    grid-template-columns: 1.8fr 1.2fr 1fr 0.8fr auto;
  }

  .utility-panel__body--grid6 {
    grid-template-columns: 1.8fr repeat(6, minmax(0, 1fr));
  }

  .utility-panel__footer {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
    justify-content: flex-end;
  }

  .utility-field {
    margin: 0;
  }

  .utility-field--wide {
    min-width: 0;
  }

  .utility-field--narrow {
    min-width: 150px;
  }

  .utility-field--action {
    display: flex;
    align-items: end;
  }

  .utility-field--action :global(.btn) {
    min-width: 132px;
  }

  .mini-ghost {
    border: 1px solid color-mix(in srgb, var(--border) 80%, transparent);
    background: color-mix(in srgb, var(--surface) 88%, transparent);
    color: var(--text);
    border-radius: 999px;
    padding: 8px 12px;
    font: inherit;
    font-weight: 600;
    font-size: 0.84rem;
    line-height: 1.15;
    text-decoration: none;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
  }

  .mini-ghost:hover:not(:disabled) {
    background: color-mix(in srgb, var(--surface-2) 84%, transparent);
  }

  .mini-ghost:focus-visible,
  .pill-btn:focus-visible,
  .active-view-chip:focus-visible,
  .search-bar__clear:focus-visible,
  .top-actions-menu__section button:focus-visible,
  .top-actions-menu__section a:focus-visible,
  .row-menu__panel button:focus-visible {
    outline: none;
    box-shadow: 0 0 0 3px color-mix(in srgb, var(--accent-2) 14%, transparent);
    border-color: color-mix(in srgb, var(--accent-2) 30%, var(--border));
  }

  .mini-ghost.danger {
    border-color: color-mix(in srgb, #c62828 28%, var(--border));
    color: color-mix(in srgb, #c62828 72%, var(--text));
  }

  .mini-ghost:disabled {
    opacity: 0.55;
  }

  .tools-grid {
    display: grid;
    gap: 10px;
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }

  .tool-tile {
    text-align: left;
    border: 1px solid color-mix(in srgb, var(--border) 80%, transparent);
    background: color-mix(in srgb, var(--surface-2) 72%, var(--surface));
    border-radius: 14px;
    padding: 12px;
    display: grid;
    gap: 2px;
    color: inherit;
    text-decoration: none;
    box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.25);
  }

  .tool-tile:hover:not(:disabled) {
    border-color: color-mix(in srgb, var(--accent-2) 26%, var(--border));
    background: color-mix(in srgb, var(--accent-2) 6%, var(--surface));
  }

  .tool-tile:disabled {
    opacity: 0.55;
  }

  .tool-tile strong {
    font-size: 0.95rem;
  }

  .tool-tile small {
    color: var(--text-muted);
  }

  .history-inline-actions {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
    justify-content: flex-end;
  }

  .history-layout {
    display: grid;
    grid-template-columns: minmax(240px, 0.9fr) minmax(0, 1.4fr);
    gap: 12px;
  }

  .snapshot-column,
  .compare-column {
    min-width: 0;
  }

  .snapshot-stack {
    display: grid;
    gap: 8px;
    max-height: 340px;
    overflow: auto;
    padding-right: 2px;
  }

  .snapshot-item {
    border-radius: 14px;
    border: 1px solid color-mix(in srgb, var(--border) 78%, transparent);
    background: color-mix(in srgb, var(--surface-2) 75%, transparent);
    padding: 10px;
    display: grid;
    gap: 8px;
  }

  .snapshot-item.is-active {
    border-color: color-mix(in srgb, #ff3d00 26%, var(--border));
    box-shadow: 0 0 0 1px color-mix(in srgb, #ff3d00 12%, transparent);
  }

  .snapshot-item__meta {
    display: grid;
    gap: 2px;
  }

  .snapshot-item__meta small {
    color: var(--text-muted);
    font-size: 0.8rem;
  }

  .snapshot-item__actions {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }

  .compare-card {
    border-radius: 16px;
    border: 1px solid color-mix(in srgb, var(--border) 82%, transparent);
    background: color-mix(in srgb, var(--surface-2) 68%, var(--surface));
    padding: 10px;
    display: grid;
    gap: 10px;
    min-height: 100%;
  }

  .compare-card__head {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 10px;
    flex-wrap: wrap;
  }

  .compare-card__head small {
    display: block;
    color: var(--text-muted);
    margin-top: 2px;
  }

  .compare-stats {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 8px;
  }

  .compare-stats > div {
    border-radius: 12px;
    border: 1px solid color-mix(in srgb, var(--border) 78%, transparent);
    background: color-mix(in srgb, var(--surface) 84%, transparent);
    padding: 8px 10px;
    display: grid;
    gap: 2px;
  }

  .compare-stats span {
    font-size: 0.72rem;
    color: var(--text-muted);
    text-transform: uppercase;
    letter-spacing: 0.06em;
    font-weight: 700;
  }

  .compare-stats strong {
    font-family: 'Space Grotesk', 'Manrope', sans-serif;
    font-size: 1rem;
    line-height: 1.05;
  }

  .compare-stats .accent-add { border-color: color-mix(in srgb, var(--accent-3) 30%, var(--border)); }
  .compare-stats .accent-update { border-color: color-mix(in srgb, var(--accent-2) 30%, var(--border)); }
  .compare-stats .accent-remove { border-color: color-mix(in srgb, #c62828 25%, var(--border)); }

  .diff-tabs {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 8px;
  }

  .diff-tabs button {
    border: 1px solid color-mix(in srgb, var(--border) 80%, transparent);
    background: color-mix(in srgb, var(--surface) 88%, transparent);
    color: var(--text);
    border-radius: 10px;
    padding: 8px 10px;
    font: inherit;
    font-weight: 600;
    text-align: left;
  }

  .diff-tabs button.active {
    border-color: color-mix(in srgb, #ff3d00 26%, var(--border));
    background: color-mix(in srgb, #ff3d00 8%, var(--surface));
  }

  .diff-feed {
    display: grid;
    gap: 8px;
    max-height: 260px;
    overflow: auto;
    padding-right: 2px;
  }

  .diff-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    border-radius: 12px;
    border: 1px solid color-mix(in srgb, var(--border) 74%, transparent);
    background: color-mix(in srgb, var(--surface) 80%, transparent);
    padding: 9px 10px;
  }

  .diff-row > div {
    min-width: 0;
    display: grid;
    gap: 2px;
  }

  .diff-row strong,
  .diff-row small {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .diff-row small {
    color: var(--text-muted);
    font-size: 0.77rem;
  }

  .diff-row--stack {
    display: grid;
    align-items: stretch;
  }

  .diff-row--stack > div {
    border-radius: 10px;
    border: 1px solid color-mix(in srgb, var(--border) 65%, transparent);
    padding: 8px;
    background: color-mix(in srgb, var(--surface-2) 70%, transparent);
  }

  .diff-label {
    font-size: 0.71rem;
    text-transform: uppercase;
    letter-spacing: 0.06em;
    color: var(--text-muted);
    font-weight: 700;
  }

  .selection-dock {
    border-radius: 16px;
    border: 1px solid color-mix(in srgb, var(--accent-2) 18%, var(--border));
    background:
      linear-gradient(180deg, color-mix(in srgb, var(--accent-2) 4%, var(--surface)), color-mix(in srgb, var(--surface) 96%, transparent));
    padding: 10px;
    display: grid;
    gap: 8px;
  }

  .selection-dock__row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    flex-wrap: wrap;
  }

  .selection-dock__meta {
    display: grid;
    gap: 2px;
  }

  .selection-dock__meta small {
    color: var(--text-muted);
  }

  .selection-dock__actions {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }

  .selection-dock__panel {
    display: grid;
    grid-template-columns: minmax(150px, 1fr) auto minmax(150px, 1fr) auto auto auto auto;
    gap: 8px;
    align-items: end;
  }

  .list-shell {
    border-radius: 18px;
    border: 1px solid color-mix(in srgb, var(--border) 84%, transparent);
    background:
      radial-gradient(900px 240px at -10% 0%, color-mix(in srgb, var(--accent-2) 5%, transparent), transparent 60%),
      color-mix(in srgb, var(--surface) 92%, transparent);
    padding: 12px;
    display: grid;
    gap: 10px;
  }

  .list-shell__header {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 12px;
    flex-wrap: wrap;
  }

  .list-shell__header h2 {
    font-size: 1.16rem;
    margin: 0;
  }

  .list-shell__header p {
    margin: 2px 0 0;
    color: var(--text-muted);
    font-size: 0.9rem;
  }

  .list-shell__header-actions {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }

  .channel-list {
    display: grid;
    gap: 8px;
    position: relative;
    isolation: isolate;
  }

  .channel-list.is-compact {
    gap: 6px;
  }

  .channel-row {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    gap: 14px;
    align-items: center;
    border-radius: 16px;
    border: 1px solid color-mix(in srgb, var(--border) 78%, transparent);
    background: color-mix(in srgb, var(--surface-2) 74%, var(--surface));
    padding: 12px;
    position: relative;
    overflow: visible;
    z-index: 0;
    transition: border-color 0.16s ease, box-shadow 0.16s ease, transform 0.16s ease;
  }

  .channel-list.is-compact .channel-row {
    padding-top: 8px;
    padding-bottom: 8px;
  }

  .channel-row:hover {
    border-color: color-mix(in srgb, var(--accent-2) 22%, var(--border));
    box-shadow: var(--shadow-soft);
    transform: translateY(-1px);
    z-index: 2;
  }

  .channel-row:focus-within {
    z-index: 5;
  }

  .channel-row.is-selected {
    border-color: color-mix(in srgb, var(--accent-2) 26%, var(--border));
    background:
      radial-gradient(480px 120px at 0% 0%, color-mix(in srgb, var(--accent-2) 8%, transparent), transparent 70%),
      color-mix(in srgb, var(--surface) 94%, var(--surface-2));
    box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--accent-2) 10%, transparent);
  }

  .channel-row.is-selected::before {
    content: '';
    position: absolute;
    inset: 11px auto 11px 8px;
    width: 2px;
    border-radius: 999px;
    background: color-mix(in srgb, var(--accent-2) 62%, white);
    opacity: 0.72;
  }

  .channel-row.is-editing {
    align-items: start;
  }

  .channel-row__leading {
    display: flex;
    align-items: center;
    gap: 14px;
    min-width: 0;
    padding-left: 4px;
  }

  .row-select {
    position: relative;
    width: 24px;
    height: 24px;
    flex: 0 0 24px;
    display: grid;
    place-items: center;
    border-radius: 999px;
    cursor: pointer;
  }

  .row-select input[type='checkbox'] {
    position: absolute;
    inset: 0;
    margin: 0;
    opacity: 0;
    cursor: pointer;
  }

  .row-select__control {
    width: 18px;
    height: 18px;
    border-radius: 999px;
    border: 1px solid color-mix(in srgb, var(--border) 88%, transparent);
    background: color-mix(in srgb, var(--surface) 92%, transparent);
    display: grid;
    place-items: center;
    box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.22);
    transition: border-color 0.14s ease, background 0.14s ease, box-shadow 0.14s ease, transform 0.14s ease;
  }

  .row-select__control::after {
    content: '';
    width: 7px;
    height: 7px;
    border-radius: 999px;
    background: color-mix(in srgb, var(--accent-2) 84%, white);
    transform: scale(0.2);
    opacity: 0;
    transition: transform 0.14s ease, opacity 0.14s ease;
  }

  .row-select input[type='checkbox']:checked + .row-select__control {
    border-color: color-mix(in srgb, var(--accent-2) 34%, var(--border));
    background: color-mix(in srgb, var(--accent-2) 10%, var(--surface));
    box-shadow:
      inset 0 0 0 1px color-mix(in srgb, var(--accent-2) 14%, transparent),
      0 0 0 2px color-mix(in srgb, var(--accent-2) 7%, transparent);
  }

  .row-select input[type='checkbox']:checked + .row-select__control::after {
    transform: scale(1);
    opacity: 1;
  }

  .row-select:hover .row-select__control {
    border-color: color-mix(in srgb, var(--accent-2) 22%, var(--border));
    transform: translateY(-1px);
  }

  .row-select input[type='checkbox']:focus-visible + .row-select__control {
    outline: none;
    box-shadow:
      0 0 0 3px color-mix(in srgb, var(--accent-2) 14%, transparent),
      inset 0 1px 0 rgba(255, 255, 255, 0.22);
  }

  .channel-avatar {
    width: 48px;
    height: 48px;
    border-radius: 50%;
    object-fit: cover;
    border: 1px solid color-mix(in srgb, var(--border) 76%, transparent);
    background: color-mix(in srgb, var(--surface) 90%, transparent);
    flex: 0 0 auto;
  }

  .channel-avatar--fallback {
    display: grid;
    place-items: center;
    font-weight: 700;
    font-size: 0.95rem;
    background:
      linear-gradient(145deg, color-mix(in srgb, #ff3d00 14%, var(--surface)), color-mix(in srgb, var(--accent-2) 10%, var(--surface)));
    color: var(--text);
  }

  .channel-row__content {
    min-width: 0;
  }

  .channel-meta {
    display: grid;
    gap: 5px;
    min-width: 0;
  }

  .channel-meta__line1 {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    flex-wrap: wrap;
  }

  .channel-meta__line1 strong {
    font-size: 1.02rem;
    line-height: 1.15;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .channel-row__actions {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 8px;
    flex-wrap: wrap;
    position: relative;
    z-index: 2;
  }

  @media (hover: hover) and (pointer: fine) {
    .channel-row__actions {
      opacity: 0.78;
      transition: opacity 0.16s ease;
    }

    .channel-row:hover .channel-row__actions,
    .channel-row:focus-within .channel-row__actions,
    .channel-row.is-editing .channel-row__actions {
      opacity: 1;
    }
  }

  .row-editing-note {
    font-size: 0.82rem;
    color: var(--text-muted);
    font-weight: 700;
    text-transform: uppercase;
    letter-spacing: 0.06em;
  }

  .channel-editor {
    display: grid;
    grid-template-columns: 1.1fr 1.2fr 1.2fr 0.8fr auto;
    gap: 8px;
    align-items: end;
  }

  .channel-editor__actions {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
    align-items: end;
  }

  .row-menu {
    position: relative;
    z-index: 3;
  }

  .row-menu summary {
    list-style: none;
    display: inline-flex;
  }

  .row-menu summary::-webkit-details-marker {
    display: none;
  }

  .row-menu[open] summary {
    border-color: color-mix(in srgb, var(--accent-2) 28%, var(--border));
    background: color-mix(in srgb, var(--accent-2) 8%, var(--surface));
  }

  .row-menu[open] {
    z-index: 12;
  }

  .row-menu__panel {
    position: absolute;
    right: 0;
    top: calc(100% + 6px);
    min-width: 220px;
    z-index: 80;
    border-radius: 12px;
    border: 1px solid color-mix(in srgb, var(--border) 84%, transparent);
    background: color-mix(in srgb, var(--surface) 96%, transparent);
    box-shadow: var(--shadow);
    padding: 6px;
    display: grid;
    gap: 4px;
  }

  .row-menu__panel button {
    border: none;
    background: transparent;
    color: var(--text);
    text-align: left;
    font: inherit;
    padding: 8px 10px;
    border-radius: 9px;
    white-space: nowrap;
  }

  .row-menu__panel button:hover:not(:disabled) {
    background: color-mix(in srgb, var(--surface-2) 86%, transparent);
  }

  .row-menu__panel button.danger {
    color: color-mix(in srgb, #c62828 72%, var(--text));
  }

  .row-menu__panel button:disabled {
    opacity: 0.55;
  }

  .source-pill {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    border-radius: 999px;
    border: 1px solid var(--badge-border);
    background: var(--badge-bg);
    color: var(--text);
    padding: 4px 8px;
    font-size: 0.72rem;
    font-weight: 700;
    line-height: 1;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    white-space: nowrap;
  }

  .source-pill--manual {
    border-color: color-mix(in srgb, #ff3d00 20%, var(--border));
    background: color-mix(in srgb, #ff3d00 8%, transparent);
  }

  .source-pill--import {
    border-color: color-mix(in srgb, var(--accent-2) 22%, var(--border));
    background: color-mix(in srgb, var(--accent-2) 6%, transparent);
  }

  .source-pill--connector {
    border-color: color-mix(in srgb, var(--accent-3) 28%, var(--border));
    background: color-mix(in srgb, var(--accent-3) 9%, transparent);
  }

  .pagination-strip {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
    border-top: 1px solid color-mix(in srgb, var(--border) 70%, transparent);
    padding-top: 8px;
  }

  .pagination-strip__info {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    color: var(--text-muted);
    font-size: 0.83rem;
  }

  .pagination-strip__actions {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }

  .pagination-strip__controls {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    margin-left: auto;
  }

  .footer-picker {
    position: relative;
    flex: 0 0 auto;
  }

  .footer-picker > summary {
    list-style: none;
  }

  .footer-picker > summary::-webkit-details-marker {
    display: none;
  }

  .footer-picker__summary {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    min-height: 42px;
    border: 1px solid color-mix(in srgb, var(--border) 76%, transparent);
    border-radius: 999px;
    background: color-mix(in srgb, var(--surface) 88%, transparent);
    padding: 5px 10px 5px 12px;
    color: var(--text-muted);
    cursor: pointer;
    user-select: none;
    transition: border-color 0.14s ease, background 0.14s ease, box-shadow 0.14s ease;
  }

  .footer-picker__summary::after {
    content: '';
    width: 7px;
    height: 7px;
    border-right: 1.5px solid color-mix(in srgb, var(--text-muted) 90%, transparent);
    border-bottom: 1.5px solid color-mix(in srgb, var(--text-muted) 90%, transparent);
    transform: rotate(45deg) translateY(-1px);
    margin-left: 2px;
    transition: transform 0.14s ease;
  }

  .footer-picker[open] > .footer-picker__summary {
    border-color: color-mix(in srgb, var(--accent-2) 24%, var(--border));
    background: color-mix(in srgb, var(--accent-2) 8%, var(--surface));
    box-shadow: 0 0 0 1px color-mix(in srgb, var(--accent-2) 8%, transparent);
  }

  .footer-picker[open] > .footer-picker__summary::after {
    transform: rotate(225deg) translateY(1px);
  }

  .footer-picker__label {
    font-size: 0.78rem;
    font-weight: 700;
    letter-spacing: 0.03em;
    white-space: nowrap;
  }

  .footer-picker__value {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 2ch;
    padding: 4px 10px;
    border-radius: 999px;
    border: 1px solid color-mix(in srgb, var(--border) 72%, transparent);
    background: color-mix(in srgb, var(--surface-2) 86%, transparent);
    color: var(--text);
    font-size: 0.84rem;
    font-weight: 600;
    line-height: 1;
  }

  .footer-picker__panel {
    position: absolute;
    right: 0;
    bottom: calc(100% + 8px);
    z-index: 40;
    min-width: 150px;
    max-width: min(240px, 80vw);
    max-height: 260px;
    overflow: auto;
    border-radius: 12px;
    border: 1px solid color-mix(in srgb, var(--border) 86%, transparent);
    background: color-mix(in srgb, var(--surface) 96%, transparent);
    box-shadow: var(--shadow);
    padding: 6px;
    display: grid;
    gap: 4px;
  }

  .footer-picker__panel--page {
    min-width: 120px;
  }

  .footer-picker__panel--size {
    min-width: 140px;
  }

  .footer-picker__option {
    border: none;
    background: transparent;
    color: var(--text);
    text-align: left;
    font: inherit;
    border-radius: 9px;
    padding: 8px 10px;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    cursor: pointer;
  }

  .footer-picker__option:hover {
    background: color-mix(in srgb, var(--surface-2) 84%, transparent);
  }

  .footer-picker__option.is-active {
    background: color-mix(in srgb, var(--accent-2) 8%, transparent);
    box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--accent-2) 16%, transparent);
  }

  .footer-picker__option span {
    font-weight: 600;
  }

  .footer-picker__option em {
    font-style: normal;
    color: var(--text-muted);
    font-size: 0.78rem;
  }

  .footer-picker > summary:focus-visible,
  .footer-picker__option:focus-visible {
    outline: none;
    box-shadow: 0 0 0 3px color-mix(in srgb, var(--accent-2) 14%, transparent);
  }

  .subtle-pill {
    display: inline-flex;
    align-items: center;
    border-radius: 999px;
    border: 1px solid color-mix(in srgb, #ff3d00 20%, var(--border));
    background: color-mix(in srgb, #ff3d00 7%, transparent);
    padding: 4px 8px;
    color: var(--text);
  }

  .empty-state {
    display: grid;
    place-items: center;
    gap: 6px;
    text-align: center;
    min-height: 160px;
    border-radius: 16px;
    border: 1px dashed color-mix(in srgb, var(--border) 78%, transparent);
    background: color-mix(in srgb, var(--surface-2) 70%, transparent);
    padding: 18px;
  }

  .empty-state.compact {
    min-height: 0;
    padding: 14px;
  }

  .empty-state--primary {
    min-height: 220px;
    background:
      radial-gradient(380px 160px at 50% 0%, color-mix(in srgb, var(--accent-2) 7%, transparent), transparent 75%),
      color-mix(in srgb, var(--surface-2) 74%, transparent);
  }

  .empty-state__icon {
    width: 42px;
    height: 42px;
    border-radius: 50%;
    display: grid;
    place-items: center;
    border: 1px solid color-mix(in srgb, #ff3d00 24%, var(--border));
    background: color-mix(in srgb, #ff3d00 8%, transparent);
    color: color-mix(in srgb, var(--text) 90%, #ff3d00);
    font-weight: 700;
    font-size: 1rem;
    margin-bottom: 2px;
  }

  .empty-state__actions {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
    justify-content: center;
    margin-top: 4px;
  }

  .empty-state small {
    color: var(--text-muted);
    max-width: 50ch;
  }

  :global(.field input),
  :global(.field select),
  :global(.field textarea) {
    width: 100%;
    padding: 10px 12px;
    border-radius: 12px;
    border: 1px solid color-mix(in srgb, var(--border) 84%, transparent);
    background: color-mix(in srgb, var(--surface) 92%, transparent);
    color: var(--text);
    font: inherit;
    transition: border-color 0.15s ease, box-shadow 0.15s ease, background 0.15s ease;
  }

  :global(.field input:focus),
  :global(.field select:focus),
  :global(.field textarea:focus) {
    outline: none;
    border-color: color-mix(in srgb, #ff3d00 28%, var(--border));
    box-shadow: 0 0 0 3px color-mix(in srgb, #ff3d00 10%, transparent);
    background: color-mix(in srgb, var(--surface) 96%, transparent);
  }

  @media (max-width: 1320px) {
    .utility-panel__body--grid4 {
      grid-template-columns: 1fr 1fr;
    }

    .utility-panel__body--grid6 {
      grid-template-columns: repeat(3, minmax(0, 1fr));
    }

    .tools-grid {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }

    .history-layout {
      grid-template-columns: 1fr;
    }

    .channel-editor {
      grid-template-columns: 1fr 1fr;
    }

    .selection-dock__panel {
      grid-template-columns: 1fr 1fr;
    }
  }

  @media (max-width: 980px) {
    .channel-shell__topbar {
      grid-template-columns: 1fr;
    }

    .topbar-controls {
      justify-content: flex-start;
    }

    .channel-row {
      grid-template-columns: 1fr;
      align-items: stretch;
      gap: 10px;
    }

    .channel-row__leading {
      justify-content: flex-start;
    }

    .channel-row__actions {
      justify-content: flex-start;
    }

    .channel-row.is-editing .channel-row__leading {
      align-items: center;
    }

    .channel-editor {
      grid-template-columns: 1fr;
    }

    .compare-stats {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }

    .diff-tabs {
      grid-template-columns: 1fr;
    }
  }

  @media (max-width: 700px) {
    .channel-shell {
      padding: 10px;
      border-radius: 16px;
    }

    .channels-header__stats {
      width: 100%;
      justify-content: flex-start;
    }

    .topbar-controls {
      width: 100%;
    }

    .pill-btn {
      flex: 1 1 calc(50% - 4px);
      justify-content: center;
    }

    .top-actions-menu {
      flex: 1 1 calc(50% - 4px);
    }

    .top-actions-menu > summary {
      width: 100%;
      justify-content: center;
      display: flex;
    }

    .top-actions-menu__panel {
      right: 0;
      left: 0;
      width: auto;
    }

    .utility-panel__body--grid4,
    .utility-panel__body--grid6,
    .tools-grid,
    .selection-dock__panel {
      grid-template-columns: 1fr;
    }

    .history-inline-actions {
      width: 100%;
      justify-content: flex-start;
    }

    .list-shell__header-actions,
    .pagination-strip__actions {
      width: 100%;
      display: grid;
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }

    .pagination-strip__controls {
      width: 100%;
      justify-content: space-between;
    }

    .footer-picker {
      flex: 1 1 calc(50% - 4px);
    }

    .footer-picker__summary {
      width: 100%;
      justify-content: space-between;
    }

    .footer-picker__panel {
      left: 0;
      right: 0;
      width: auto;
    }

    .row-menu__panel {
      left: 0;
      right: auto;
    }

    .active-view-bar {
      align-items: stretch;
    }

    .active-view-bar .mini-ghost {
      width: 100%;
    }

    .empty-state__actions {
      width: 100%;
    }

  .empty-state__actions :global(a),
  .empty-state__actions :global(button) {
      flex: 1 1 calc(50% - 4px);
      justify-content: center;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .utility-panel,
    .channel-row,
    .pill-btn,
    .mini-ghost,
    .tool-tile {
      animation: none !important;
      transition: none !important;
      transform: none !important;
    }
  }
</style>
