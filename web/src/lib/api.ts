// Thin JSON client for the MailX API. Errors become ApiError with the
// server's code and message (the server already writes them for people).

export class ApiError extends Error {
  status: number;
  code: string;
  constructor(status: number, code: string, message: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

type Options = { method?: string; body?: unknown; token?: string | null; noReferrer?: boolean; org?: string };

export async function request<T>(path: string, { method = "GET", body, token, noReferrer, org }: Options = {}): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json" };
  // A file (Blob) goes up as it is, with its own type; anything else as JSON.
  const raw = typeof Blob !== "undefined" && body instanceof Blob;
  if (body !== undefined) headers["Content-Type"] = raw ? (body as Blob).type : "application/json";
  if (token) headers.Authorization = `Bearer ${token}`;
  if (org) headers["X-MailX-Org"] = org; // the web app acting for this organization
  let res: Response;
  try {
    res = await fetch(path, { method, headers, body: body === undefined ? undefined : raw ? (body as Blob) : JSON.stringify(body), credentials: "same-origin", referrerPolicy: noReferrer ? "no-referrer" : undefined });
  } catch {
    throw new ApiError(0, "network", "Could not reach MailX. Check your connection and try again.");
  }
  const text = await res.text();
  let data: unknown = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    data = null;
  }
  if (!res.ok) {
    const err = (data as { error?: { code?: string; message?: string } } | null)?.error;
    throw new ApiError(res.status, err?.code ?? "error", friendly(res.status, err?.message));
  }
  return data as T;
}

function friendly(status: number, message?: string): string {
  if (status === 429) return "Too many tries. Wait a minute, then try again.";
  if (status >= 500 || !message) return "Something went wrong on our side. Try again in a moment.";
  return message.charAt(0).toUpperCase() + message.slice(1) + (message.endsWith(".") ? "" : ".");
}
