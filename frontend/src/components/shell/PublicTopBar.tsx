"use client";

import Link from "next/link";
import { usePathname, useSearchParams } from "next/navigation";
import { Moon, Sun } from "lucide-react";
import { useTheme } from "@/hooks/useTheme";
import PeasantWordmark from "@/components/online/PeasantWordmark";
import { loginHref } from "@/lib/signIn";
import { MARKETING_URL } from "@/lib/marketing";
import { AppFrameTestId, PublicTopBarLabel } from "@/components/shell/shellNames";

/**
 * The bar above a page somebody reads without being signed in: a shared
 * transcript, a public collective, a pull request's prompts, the privacy notice.
 * It names the product, keeps the theme in reach, and offers one way in, which
 * returns to this page once signed in. The privacy notice link shows only at
 * 768px and wider: below that the bar has no room for it, and the bar does not
 * link the notice at all.
 */
export default function PublicTopBar({ offerSignIn }: { offerSignIn: boolean }) {
  const pathname = usePathname();
  const search = useSearchParams();
  const { theme, toggle } = useTheme();
  const query = search.toString();
  const here = query ? `${pathname}?${query}` : pathname;

  return (
    <header className="on-top" data-testid={AppFrameTestId.PublicTopBar.wire}>
      <div className="on-top-inner">
        {/* Signed out, the product's home is the marketing site: a plain link
            straight there, so nothing prefetches the app's own root. */}
        {offerSignIn ? (
          <PeasantWordmark href={MARKETING_URL} label={PublicTopBarLabel.Home.wire} external />
        ) : (
          <PeasantWordmark href="/" label={PublicTopBarLabel.Home.wire} />
        )}
        <nav aria-label="site">
          <Link href="/privacy" className="on-top-privacy">
            {PublicTopBarLabel.Privacy.wire}
          </Link>
          <button
            type="button"
            className="on-icon-btn"
            onClick={toggle}
            aria-label={`switch to ${theme === "light" ? "dark" : "light"} mode`}
          >
            {theme === "light" ? <Moon aria-hidden /> : <Sun aria-hidden />}
          </button>
          {offerSignIn && (
            <Link href={loginHref(here)} className="btn btn-secondary">
              {PublicTopBarLabel.SignIn.wire}
            </Link>
          )}
        </nav>
      </div>
    </header>
  );
}
