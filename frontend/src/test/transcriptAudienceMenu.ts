import { fireEvent, screen, within } from "@testing-library/react";
import { AudienceTestId } from "@/components/transcript/audienceState";

/** The owner's state in the transcript's header, or null when this viewer is shown none. */
export const audience = () => screen.queryByTestId(AudienceTestId.Root.wire);

export const audienceTrigger = () => within(audience()!).getByRole("button");

/** The state as it reads in the header: `Acme Platform`, `2 collectives, 1 waiting`, `only you`. */
export const audienceWords = () => (audience() ? audienceTrigger().textContent!.trim() : null);

/** Opens the state's menu and returns it. */
export async function openAudience(): Promise<HTMLElement> {
  if (audienceTrigger().getAttribute("aria-expanded") !== "true") fireEvent.click(audienceTrigger());
  return within(audience()!).findByRole("menu");
}

export const rowsOf = (menu: HTMLElement) => within(menu).getAllByRole("menuitem").map((row) => row.textContent!.trim());
