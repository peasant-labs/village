import { providerDisplayName } from "@/lib/ft-ui";
import { isHarness } from "@/lib/harness";

/** A harness as people read it: the name fairtrade shows beside its mark
 *  ("claude code"). A value outside the known harnesses keeps its own name. */
export function harnessName(value: string | null | undefined): string {
  if (isHarness(value)) return providerDisplayName(value).toLowerCase();
  return value?.trim() || "unknown harness";
}
