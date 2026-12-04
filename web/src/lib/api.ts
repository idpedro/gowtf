export class ApiError extends Error {
	constructor(
		readonly status: number,
		readonly body: unknown,
	) {
		super(`API responded ${status}`);
	}
}

export async function api<T>(path: string, init?: RequestInit): Promise<T> {
	const res = await fetch(`/api${path}`, {
		...init,
		headers: { Accept: "application/json", ...init?.headers },
	});
	const body = res.headers.get("content-type")?.includes("application/json")
		? await res.json()
		: await res.text();
	if (!res.ok) throw new ApiError(res.status, body);
	return body as T;
}
