import type { RequestHandler } from './$types';
import { proxySyncAPI } from '$lib/sync-api-proxy.server';

const handler: RequestHandler = (event) => proxySyncAPI(event, 'imports');

export const POST = handler;
export const OPTIONS = handler;
