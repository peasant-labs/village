import { describe, expect, it } from "vitest";
import { WHO_CAN_READ_HELP_PUBLIC } from "@/lib/adapters/collective";
import { PUBLIC_READ_AUDIENCE, PublicReadEmpty, PublicReadNotice } from "@/components/collective/publicReadNotice";

/**
 * The help text of the public read choice, the notice before a submission and
 * the empty state of a public collective restate one server rule. Each names
 * the same audience, so a change to one that drops it goes red here.
 */
describe("the texts that restate the public read rule", () => {
  const texts = {
    "the public read choice's help": WHO_CAN_READ_HELP_PUBLIC,
    "the notice before a submission": PublicReadNotice.Line.wire,
    "the empty state's body": PublicReadEmpty.Body.wire,
  };
  for (const [name, text] of Object.entries(texts)) {
    it(`${name} names the audience "${PUBLIC_READ_AUDIENCE}"`, () => {
      expect(text).toContain(`, ${PUBLIC_READ_AUDIENCE}.`);
    });
  }

  it("the choice's help and the empty state both tie a read to the time of the contribution", () => {
    expect(WHO_CAN_READ_HELP_PUBLIC).toContain("contributed while");
    expect(PublicReadEmpty.Body.wire).toContain("contributed while");
  });
});
