import { useQuery } from "@tanstack/react-query";
import { readinessQuery } from "./readiness";

export function ReadinessPanel() {
	const { data, error, isPending } = useQuery(readinessQuery);

	if (isPending)
		return <p className="text-sm text-zinc-500">Checking the API…</p>;
	if (error)
		return (
			<p className="rounded-md border border-red-900 bg-red-950/40 p-4 text-sm text-red-300">
				API unreachable. Is <code className="font-mono">task api</code> running?
			</p>
		);

	return (
		<ul className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
			{Object.entries(data.modules)
				.sort(([a], [b]) => a.localeCompare(b))
				.map(([module, status]) => {
					const ok = status === "ok";
					return (
						<li
							key={module}
							className="rounded-lg border border-zinc-800 bg-zinc-900 p-4"
						>
							<div className="flex items-center gap-2">
								<span
									className={`size-2 rounded-full ${ok ? "bg-emerald-400" : "bg-red-400"}`}
								/>
								<span className="font-mono text-sm">{module}</span>
							</div>
							<p
								className={`mt-2 text-xs ${ok ? "text-zinc-500" : "text-red-300"}`}
							>
								{ok ? "database reachable" : status}
							</p>
						</li>
					);
				})}
		</ul>
	);
}
