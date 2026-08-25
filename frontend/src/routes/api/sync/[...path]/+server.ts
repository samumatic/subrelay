import type { RequestHandler } from './$types';
import { proxySyncAPI } from '$lib/sync-api-proxy.server';

const handler: RequestHandler = (event) => proxySyncAPI(event, 'sync');

export const GET = handler;
export const HEAD = handler;
export const POST = handler;
export const OPTIONS = handler;
