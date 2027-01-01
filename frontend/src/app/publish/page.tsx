import { redirect } from "next/navigation";

/**
 * The address the publishing dashboard had. The sessions a person published are
 * on home, so it leads there. A visitor with no session is sent to log in before
 * this page is reached (`src/proxy.ts`), and comes back through here.
 */
export default function PublishRoute() {
  redirect("/");
}
