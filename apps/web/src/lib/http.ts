/**
 * Headers the API requires on every write authenticated by the browser
 * session cookie; a cross-site page cannot set them, which blocks CSRF.
 */
export const webClientHeaders = { 'X-LabKit-Client': 'web' } as const;

export async function readAPIError(response: Response, fallback: string) {
  try {
    const payload = (await response.json()) as {
      error?: { message?: string };
      message?: string;
    };
    if (typeof payload?.error?.message === 'string' && payload.error.message.trim() !== '') {
      return payload.error.message.trim();
    }
    if (typeof payload?.message === 'string' && payload.message.trim() !== '') {
      return payload.message.trim();
    }
  } catch {
    try {
      const text = await response.text();
      if (text.trim() !== '') {
        return text.trim();
      }
    } catch {
      return fallback;
    }
  }
  return fallback;
}
