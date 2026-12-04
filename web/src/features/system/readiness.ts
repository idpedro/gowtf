import { queryOptions } from "@tanstack/react-query";
import { ApiError, api } from "#/lib/api";

export type Readiness = { modules: Record<string, string> };

export const readinessQuery = queryOptions({
	queryKey: ["system", "readiness"],
	queryFn: async (): Promise<Readiness> => {
		try {
			return await api<Readiness>("/readyz");
		} catch (err) {
			if (err instanceof ApiError && err.status === 503)
				return err.body as Readiness;
			throw err;
		}
	},
	refetchInterval: 5_000,
});
