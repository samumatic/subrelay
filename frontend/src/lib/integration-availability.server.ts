import type { AdminSettings } from '$lib/admin-settings.server';
import { fetchAdminSettings } from '$lib/admin-settings.server';
import type { UserConnectorSettings } from '$lib/user-connectors.server';

export type IntegrationAvailability = {
  newpipe: boolean;
  invidious: boolean;
  tubeshelf: boolean;
  youtube: boolean;
};

export function integrationAvailabilityFromSettings(
  settings: AdminSettings | null | undefined
): IntegrationAvailability {
  return {
    newpipe: settings?.enableCompanionUploads !== false,
    invidious: settings?.enableInvidiousSync !== false,
    tubeshelf: settings?.enableTubeShelfSync !== false,
    youtube: settings?.enableYouTubeImport !== false
  };
}

export async function loadIntegrationAvailability(): Promise<IntegrationAvailability> {
  const settings = await fetchAdminSettings();
  return integrationAvailabilityFromSettings(settings);
}

export function applyAvailabilityToUserConnectors(
  settings: UserConnectorSettings,
  availability: IntegrationAvailability
): UserConnectorSettings {
  return {
    newpipe: {
      enabled: availability.newpipe && settings.newpipe.enabled
    },
    invidious: {
      enabled: availability.invidious && settings.invidious.enabled,
      instance: settings.invidious.instance
    },
    tubeshelf: {
      enabled: availability.tubeshelf && settings.tubeshelf.enabled,
      endpoint: settings.tubeshelf.endpoint,
      hasApiKey: settings.tubeshelf.hasApiKey,
      syncWatched: settings.tubeshelf.syncWatched
    }
  };
}
