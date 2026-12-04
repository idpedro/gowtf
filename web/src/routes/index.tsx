import { createFileRoute } from "@tanstack/react-router";
import { ReadinessPanel } from "#/features/system/readiness-panel";

export const Route = createFileRoute("/")({ component: SystemPage });

function SystemPage() {
	return (
		<section className="space-y-4">
			<header>
				<h1 className="text-xl font-semibold">System</h1>
				<p className="text-sm text-zinc-400">
					Each module checks its own database pool.
				</p>
			</header>
			<ReadinessPanel />
		</section>
	);
}
