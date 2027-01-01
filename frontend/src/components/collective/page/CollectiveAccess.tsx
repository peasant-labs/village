import { whoCanPublishText, whoCanReadText, yourRoleText, type PolicyInput } from "@/lib/adapters/collective";
import { CollectivePolicyLabel } from "@/lib/collectivePolicyLabel";

/**
 * How the collective works, from the viewer's side, as one quiet line: where
 * the viewer stands, who reads, and who publishes. The words restate what the
 * server decided (`acceptance_mode`, `data_access`, `your_role`, `can_read`);
 * they decide nothing.
 */
export default function CollectiveAccess({ policy }: { policy: PolicyInput }) {
  const facts = [yourRoleText(policy), whoCanReadText(policy), whoCanPublishText(policy)];
  return (
    <ul className="on-access" aria-label={CollectivePolicyLabel.Chips.wire}>
      {facts.map((fact, index) => (
        <li key={fact}>{fact}{index < facts.length - 1 && ", "}</li>
      ))}
    </ul>
  );
}
