import { fetchAdminSettings, fetchBackendJSON } from '$lib/admin-settings.server';
import { getUserConnectorSettings } from '$lib/user-connectors.server';
import {
  applyAvailabilityToUserConnectors,
  loadIntegrationAvailability
} from '$lib/integration-availability.server';

type SubscriptionVersionSummary = {
  id: number;
  createdAt: string;
  subscriptionCount: number;
};

type TubeShelfSchedulerStatus = {
  enabled: boolean;
  scheduledUserCount: number;
  intervalMinutes: number;
  lastSyncAt?: string;
  lastSyncStatus?: string;
  nextSyncAt?: string;
};

export const load = async ({ fetch, locals }) => {
  let res: Response | null = null;
  try {
    res = await fetch('/relay/api/sync/preview');
  } catch {
    res = null;
  }
  const preview = res?.ok
    ? await res.json()
    : { hasHistory: false, additions: 0, updates: 0, removals: 0, unchanged: 0, totalCount: 0 };

  const historyPayload = await fetchBackendJSON<{ versions: SubscriptionVersionSummary[] }>(
    '/api/subscriptions/history'
  );
  const versions = historyPayload?.versions ?? [];
  const runs = versions.slice(0, 10).map((version, index) => {
    const older = versions[index + 1];
    return {
      ...version,
      delta: older ? version.subscriptionCount - older.subscriptionCount : null
    };
  });

  const availability = await loadIntegrationAvailability();
  const userConnectors = locals.user?.id
    ? await getUserConnectorSettings(locals.user.id)
        .then((settings) => applyAvailabilityToUserConnectors(settings, availability))
        .catch(() => null)
    : null;

  const scheduler = await fetchBackendJSON<TubeShelfSchedulerStatus>(
    '/api/connectors/tubeshelf/status'
  );

  const adminSettings = await fetchAdminSettings();

  return {
    preview,
    runs,
    tubeshelf: userConnectors?.tubeshelf ?? { enabled: false, endpoint: '' },
    scheduler,
    autoMergeImports: adminSettings?.autoMergeImports ?? false
  };
};
