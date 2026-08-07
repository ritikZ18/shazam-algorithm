import { engineAuthHeaders, engineUrl } from './engine-url';
import type {
  Confidence,
  DownloadFormat,
  EngineStats,
  Job,
  Match,
} from './types';

/**
 * REST client for the Phase 8 engine API.
 *
 * Every failure is normalised into an ApiError carrying a sentence that can be
 * rendered as-is. No component should ever have to interpret an HTTP status, and
 * a raw status code must never reach the screen.
 *
 * The base address is resolved per call through engineUrl() rather than captured
 * once at module load, so changing it in settings takes effect immediately
 * instead of on the next page load.
 */

export class ApiError extends Error {
  readonly status: number;
  readonly retryAfterSeconds?: number;

  constructor(message: string, status: number, retryAfterSeconds?: number) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    if (retryAfterSeconds !== undefined) {
      this.retryAfterSeconds = retryAfterSeconds;
    }
  }
}

/** Maps transport and status failures to the copy from the design system, §9. */
async function toApiError(response: Response): Promise<ApiError> {
  let detail = '';
  try {
    const body: unknown = await response.json();
    if (body && typeof body === 'object' && 'error' in body) {
      detail = String((body as { error: unknown }).error);
    }
  } catch {
    /* body was not JSON; the status-based copy below is better anyway */
  }

  switch (response.status) {
    case 401:
    case 403:
      return new ApiError(
        'The engine rejected that access key. Check it and connect again.',
        response.status,
      );
    case 413:
      return new ApiError('That recording is too large. Try a shorter clip.', 413);
    case 429: {
      const header = response.headers.get('Retry-After');
      const seconds = header ? Number.parseInt(header, 10) : 30;
      const wait = Number.isFinite(seconds) ? seconds : 30;
      return new ApiError(`Too many requests. Try again in ${wait}s.`, 429, wait);
    }
    case 503:
      return new ApiError('The engine is starting up. Try again shortly.', 503);
    default:
      return new ApiError(
        detail || "Something went wrong talking to the engine. Try again.",
        response.status,
      );
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const base = engineUrl();
  let response: Response;
  try {
    response = await fetch(`${base}${path}`, {
      ...init,
      headers: { ...engineAuthHeaders(), ...init?.headers },
    });
  } catch {
    // A network-level failure is indistinguishable from the engine being down,
    // from a tunnel that has stopped, and from a CORS rejection — the browser
    // deliberately does not say which. The advice is the same for all three, and
    // naming the address is what makes it actionable.
    throw new ApiError(`Can't reach the engine at ${base}.`, 0);
  }
  if (!response.ok) throw await toApiError(response);
  return (await response.json()) as T;
}

export interface IdentifyResponse {
  matches: Match[];
  confidence: Confidence;
}

/** Identify a recording from a file the user picked. The escape hatch for every
 *  microphone failure state, so it must work without mic permission. */
export async function identifyFile(
  file: File,
  signal?: AbortSignal,
): Promise<IdentifyResponse> {
  const form = new FormData();
  form.append('audio', file);
  return request<IdentifyResponse>('/api/v1/identify', {
    method: 'POST',
    body: form,
    ...(signal ? { signal } : {}),
  });
}

export async function fetchStats(signal?: AbortSignal): Promise<EngineStats> {
  return request<EngineStats>('/api/v1/stats', signal ? { signal } : undefined);
}

export async function startDownload(
  songId: number,
  format: DownloadFormat,
): Promise<{ jobId: string }> {
  return request<{ jobId: string }>(`/api/v1/songs/${songId}/download`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ format }),
  });
}

export async function fetchJob(jobId: string, signal?: AbortSignal): Promise<Job> {
  return request<Job>(
    `/api/v1/downloads/${jobId}`,
    signal ? { signal } : undefined,
  );
}

/** The engine streams the finished file with Range support, so this is a plain
 *  link rather than a fetch — the browser's own download UI is better than
 *  anything reimplemented here. */
export function downloadFileUrl(jobId: string): string {
  return `${engineUrl()}/api/v1/downloads/${jobId}/file`;
}
