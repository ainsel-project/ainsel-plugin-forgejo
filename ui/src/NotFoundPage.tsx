// The page an unknown route falls back to. The UI ships no client-side router:
// the console resolves plugin pages from the static manifest, so a route the
// manifest does not name — an old /setup bookmark, a page whose component was
// dropped — never reaches a page component. This is the not-found the routes
// that used to resolve read as, so an old link says "page not found" and
// offers the way back rather than a blank screen.
import { Panel } from "@ainsel/plugin-sdk";

export function NotFoundPage() {
  return (
    <Panel className="forgejo-not-found" title="Page not found">
      <div className="stack gap-sm">
        <p className="text-sm text-muted flush">
          There is no page here. This plugin moved: the setup wizard is gone and the plugin only observes.
        </p>
        <p className="flush">
          <a className="text-link" href="work">
            Issues &amp; PRs
          </a>
        </p>
      </div>
    </Panel>
  );
}
