import { json } from '@sveltejs/kit';
import {
  getUserConnectorSettings,
  saveUserConnectorSettings,
  type TubeShelfApiKeyChange,
  type UserConnectorSettings
} from '$lib/user-connectors.server';
import {
  applyAvailabilityToUserConnectors,
  loadIntegrationAvailability,
  type IntegrationAvailability
} from '$lib/integration-availability.server';

type ConnectorPayload = {
  newpipe?: {
    enabled?: unknown;
  };
  invidious?: {
    enabled?: unknown;
    instance?: unknown;
  };
  tubeshelf?: {
    enabled?: unknown;
    endpoint?: unknown;
    syncWatched?: unknown;
    apiKey?: unknown;
    clearApiKey?: unknown;
  };
};

function responsePayload(settings: UserConnectorSettings, availability: IntegrationAvailability) {
  return {
    settings: applyAvailabilityToUserConnectors(settings, availability),
    availability
  };
}

export const GET = async ({ locals }) => {
  if (!locals.user?.id) {
    return json({ error: 'unauthorized' }, { status: 401 });
  }

  const [settings, availability] = await Promise.all([
    getUserConnectorSettings(locals.user.id),
    loadIntegrationAvailability()
  ]);
  return json(responsePayload(settings, availability));
};

export const PUT = async ({ locals, request }) => {
  if (!locals.user?.id) {
    return json({ error: 'unauthorized' }, { status: 401 });
  }

  const payload = (await request.json().catch(() => null)) as ConnectorPayload | null;
  if (!payload || typeof payload !== 'object') {
    return json({ error: 'Invalid JSON payload.' }, { status: 400 });
  }

  const next: UserConnectorSettings = {
    newpipe: {
      enabled: Boolean(payload.newpipe?.enabled)
    },
    invidious: {
      enabled: Boolean(payload.invidious?.enabled),
      instance: typeof payload.invidious?.instance === 'string' ? payload.invidious.instance : ''
    },
    tubeshelf: {
      enabled: Boolean(payload.tubeshelf?.enabled),
      endpoint: typeof payload.tubeshelf?.endpoint === 'string' ? payload.tubeshelf.endpoint : '',
      hasApiKey: false,
      syncWatched: payload.tubeshelf?.syncWatched !== false
    }
  };

  try {
    const [availability, current] = await Promise.all([
      loadIntegrationAvailability(),
      getUserConnectorSettings(locals.user.id)
    ]);

    const merged: UserConnectorSettings = {
      newpipe: {
        enabled: availability.newpipe ? next.newpipe.enabled : current.newpipe.enabled
      },
      invidious: {
        enabled: availability.invidious ? next.invidious.enabled : current.invidious.enabled,
        instance: availability.invidious ? next.invidious.instance : current.invidious.instance
      },
      tubeshelf: {
        enabled: availability.tubeshelf ? next.tubeshelf.enabled : current.tubeshelf.enabled,
        endpoint: availability.tubeshelf ? next.tubeshelf.endpoint : current.tubeshelf.endpoint,
        hasApiKey: current.tubeshelf.hasApiKey,
        syncWatched: availability.tubeshelf ? next.tubeshelf.syncWatched : current.tubeshelf.syncWatched
      }
    };

    const apiKeyChange: TubeShelfApiKeyChange = availability.tubeshelf
      ? {
          apiKey: typeof payload.tubeshelf?.apiKey === 'string' ? payload.tubeshelf.apiKey : '',
          clearApiKey: payload.tubeshelf?.clearApiKey === true
        }
      : {};

    const saved = await saveUserConnectorSettings(locals.user.id, merged, apiKeyChange);
    return json(responsePayload(saved, availability));
  } catch (error) {
    return json(
      { error: error instanceof Error ? error.message : 'Failed to save connector settings.' },
      { status: 400 }
    );
  }
};
