import { fetchBackendJSON } from '$lib/admin-settings.server';
import { getUserConnectorSettings } from '$lib/user-connectors.server';
import {
  applyAvailabilityToUserConnectors,
  loadIntegrationAvailability
} from '$lib/integration-availability.server';

export type TubeShelfSchedulerStatus = {
  enabled: boolean;
  scheduledUserCount: number;
  intervalMinutes: number;
  lastSyncAt?: string;
  lastSyncStatus?: string;
  lastSyncError?: string;
  nextSyncAt?: string;
  watchedCount?: number;
  lastWatchedSync?: {
    at: string;
    status: 'ok' | 'error';
    error?: string;
    summary?: { remote: number; pulledNew: number; pushed: number; pushedNew: number; total: number };
  };
};

export type InvidiousSchedulerStatus = {
  enabled: boolean;
  scheduled: boolean;
  reason?: string;
};

export const load = async ({ locals }) => {
  const userConnectors =
    locals.user?.id ? await getUserConnectorSettings(locals.user.id).catch(() => null) : null;
  const availability = await loadIntegrationAvailability();
  const tubeshelfScheduler = await fetchBackendJSON<TubeShelfSchedulerStatus>(
    '/api/connectors/tubeshelf/status'
  );
  const invidiousScheduler = await fetchBackendJSON<InvidiousSchedulerStatus>(
    '/api/connectors/invidious/status'
  );

  return {
    userConnectors: userConnectors
      ? applyAvailabilityToUserConnectors(userConnectors, availability)
      : null,
    availability,
    tubeshelfScheduler,
    invidiousScheduler
  };
};
