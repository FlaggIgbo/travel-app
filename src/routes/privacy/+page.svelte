<script lang="ts">
  const lastUpdated = 'December 23, 2026';
</script>

<svelte:head>
  <title>Privacy Policy — Travel App</title>
  <meta
    name="description"
    content="Privacy policy explaining how Travel App (trip.sarl) handles OAuth sign-in, bookings, profile loyalty numbers and card products, confirmation PDF storage and AI parsing, FlightClaw tokens, and Axiom telemetry."
  />
</svelte:head>

<div class="privacy-page">
  <div class="privacy-card">
    <div class="privacy-header">
      <p class="eyebrow">Privacy Policy</p>
      <h1>How Travel App Handles Your Data</h1>
      <p class="updated">Last updated: {lastUpdated}</p>
    </div>

    <section class="privacy-section">
      <h2>1. Sign-In &amp; Account Information</h2>
      <p>
        You can use Flight Search and Route Finder without creating an account. When you sign in
        using <strong>Google</strong> or <strong>GitHub</strong> OAuth, we request only minimal
        identity scopes (<code>openid email profile</code> with PKCE for Google;
        <code>read:user user:email</code> for GitHub) and store:
      </p>
      <ul>
        <li>Your verified email address, display name, and profile avatar URL.</li>
        <li>Your immutable provider account identifier (Google <code>sub</code> or GitHub numeric user ID) to link sign-ins safely.</li>
      </ul>
      <p>
        We do <strong>not</strong> collect passwords, and we do <strong>not</strong> store your
        Google or GitHub OAuth access tokens or refresh tokens after sign-in completes. During the
        OAuth redirect, a short-lived <code>HttpOnly</code> cookie (<code>travel_oauth_state</code>,
        10-minute lifetime) prevents CSRF and verifies PKCE, then is cleared immediately on callback.
      </p>
    </section>

    <section class="privacy-section">
      <h2>2. Bookings, Trips &amp; Profile Data</h2>
      <p>
        Data you save while signed in is stored in our application database (Turso / libSQL / SQLite)
        and scoped to your account:
      </p>
      <ul>
        <li>
          <strong>Bookings &amp; segments:</strong> reservation types (flight, train, bus, hotel,
          Airbnb/homestay), confirmation codes, carriers, flight or vehicle numbers, routes,
          timestamps and timezones, seats, cabin and booking classes, passenger names, prices,
          statuses, notes, aircraft details, and metadata linking any uploaded confirmation PDF.
        </li>
        <li>
          <strong>Trips:</strong> grouped trip names, date ranges, lock settings, and covered-night
          dates.
        </li>
        <li>
          <strong>Profile — loyalty statuses:</strong> airline programs, status tiers, alliances,
          and optional <strong>loyalty member numbers</strong> you choose to save on
          <a href="/profile">Profile</a>.
        </li>
        <li>
          <strong>Profile — payment card products:</strong> only the <strong>card product name and
          issuer</strong> (for example, Chase Sapphire Reserve) and whether it is your default card,
          used to estimate travel rewards and benefits. We do <strong>not</strong> collect or store
          credit card numbers, expiration dates, CVVs, or billing addresses.
        </li>
      </ul>
    </section>

    <section class="privacy-section">
      <h2>3. Confirmation PDF Import, Stored PDFs &amp; AI Providers</h2>
      <p>
        When you import a travel confirmation PDF (up to 15 MB) in Manage Bookings:
      </p>
      <ul>
        <li>
          <strong>Stored PDFs:</strong> Your uploaded PDF is stored in object storage
          (<strong>Cloudflare R2</strong> in production, or MinIO / local disk in development)
          under a user-scoped key (<code>users/&lt;your-id&gt;/confirmations/...</code>). Stored PDFs
          are served only to the signed-in account that owns the booking.
        </li>
        <li>
          <strong>AI parsing:</strong> To extract structured booking fields, the server sends either
          the PDF file or its extracted text to a configured AI provider before falling back to a
          built-in offline parser:
          <ul>
            <li>
              <strong>Google Gemini</strong> (production when <code>GEMINI_API_KEY</code> is set) —
              receives the raw PDF bytes directly.
            </li>
            <li>
              <strong>OpenAI</strong> (fallback when <code>OPENAI_API_KEY</code> is set) — receives
              extracted PDF text (up to 24,000 characters).
            </li>
            <li>
              <strong>Ollama</strong> (non-production environments — Ollama Cloud or local Ollama) —
              receives extracted PDF text (up to 8,000 characters).
            </li>
          </ul>
        </li>
      </ul>
      <p>
        Confirmation PDFs often contain sensitive details such as passenger names, confirmation
        codes, ticket numbers, itineraries, and prices. When AI parsing is enabled, that content is
        processed by the active provider above under its privacy and data-handling terms.
      </p>
    </section>

    <section class="privacy-section">
      <h2>4. FlightClaw Live Search &amp; External Lookups</h2>
      <ul>
        <li>
          <strong>FlightClaw OAuth &amp; tokens:</strong> Connecting <strong>FlightClaw</strong> uses
          OAuth 2.1 with PKCE and a short-lived <code>HttpOnly</code> state cookie
          (<code>travel_flightclaw_oauth</code>, 10-minute lifetime). Your FlightClaw access token is
          stored server-side in <strong>Valkey</strong> with a <strong>5-minute expiration</strong>.
          If you are signed in, it is keyed to your user ID; if you browse signed out, we set an
          anonymous <code>HttpOnly</code> identifier cookie (<code>travel_flightclaw_sid</code>,
          7-day lifetime) so the app can associate your short-lived token and detect when it expires.
          If you connect anonymously and later sign in, an active token is migrated to your account.
        </li>
        <li>
          <strong>Live flight searches:</strong> When FlightClaw is connected, your search criteria
          (origin, destination, dates, cabin class, passenger count, and nonstop filter) are sent to
          FlightClaw, and returned flight offers are cached in Valkey for 5 minutes.
        </li>
        <li>
          <strong>Flight number lookups:</strong> Looking up a flight number to autofill route,
          schedule, and aircraft details may query <strong>FlightAware</strong> with only the airline
          and flight number — no personal account information is sent.
        </li>
        <li>
          <strong>Third-party links:</strong> Clicking outbound links to <strong>KAYAK</strong>,
          airline manage-booking portals, or AeroLOPA takes you to third-party sites governed by
          their own privacy policies.
        </li>
      </ul>
    </section>

    <section class="privacy-section">
      <h2>5. Sessions, Rate Limiting &amp; Security</h2>
      <ul>
        <li>
          <strong>Sessions:</strong> Signed-in sessions use random, opaque session identifiers stored
          server-side in <strong>Valkey</strong> with a 7-day expiration, sent via an
          <code>HttpOnly</code>, <code>SameSite=Lax</code> cookie (<code>travel_session</code>), and
          invalidated immediately when you click <strong>Sign Out</strong>.
        </li>
        <li>
          <strong>Rate limiting:</strong> To protect flight search, flight lookup, telemetry, and
          PDF import endpoints from abuse, we keep short-lived counters in Valkey (1-minute or
          15-minute windows) keyed by a truncated SHA-256 hash of your IP address (IPv6
          <code>/64</code> prefix) or user ID.
        </li>
      </ul>
      <p>
        We do not sell, rent, or share your personal information with third-party advertisers or data
        brokers.
      </p>
    </section>

    <section class="privacy-section">
      <h2>6. Telemetry &amp; Operational Logs (Axiom)</h2>
      <p>
        To monitor reliability and diagnose errors, when telemetry is enabled the server sends
        structured logs to <strong>Axiom</strong>:
      </p>
      <ul>
        <li>
          <strong>API request logs:</strong> HTTP method, path/route, status code, latency, client IP
          address, user agent, and server error messages for <code>/api/*</code> requests and any
          4xx/5xx responses.
        </li>
        <li>
          <strong>Browser error reports:</strong> Uncaught browser errors and unhandled promise
          rejections are sent to <code>/api/telemetry</code> (capped at 8 KB) and forwarded to Axiom
          with the error message, stack trace, current page URL, client IP address, and user agent.
        </li>
        <li>
          <strong>Operational events:</strong> OAuth and FlightClaw error codes, PDF parser engine
          and fallback events, FlightAware lookup warnings, and rate-limit events.
        </li>
      </ul>
    </section>

    <section class="privacy-section">
      <h2>7. Data Deletion &amp; Contact</h2>
      <ul>
        <li>
          <strong>Deleting a booking:</strong> You can delete any booking from
          <a href="/bookings">Manage Bookings</a>, which deletes both the booking record and its
          attached stored PDF from object storage.
        </li>
        <li>
          <strong>Failed uploads:</strong> If a confirmation PDF fails to parse or fails to
          auto-create a booking, the uploaded PDF is deleted from object storage right away.
        </li>
        <li>
          <strong>Abandoned previews:</strong> If you upload a PDF to preview and autofill the
          booking form and then cancel or leave the page without saving the booking, that unattached
          PDF is not automatically removed and may remain in object storage until cleaned up.
        </li>
        <li>
          <strong>Profile &amp; FlightClaw:</strong> You can remove saved loyalty statuses and
          payment card products anytime on <a href="/profile">Profile</a>, and disconnect FlightClaw
          anytime to clear its stored token and anonymous cookie.
        </li>
      </ul>
      <p>
        To request full deletion of your user profile, OAuth links, bookings, or any stored or
        orphaned confirmation PDFs, email
        <a href="mailto:theotherogeflagg@gmail.com">theotherogeflagg@gmail.com</a>.
      </p>
    </section>

    <div class="privacy-footer">
      <a href="/" class="back-link">← Back to Flight Search</a>
      <a href="/bookings" class="back-link">Manage Bookings →</a>
    </div>
  </div>
</div>

<style>
  .privacy-page {
    max-width: 820px;
    margin: 2.5rem auto;
    padding: 0 1.5rem;
  }

  .privacy-card {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-lg, 14px);
    box-shadow: var(--shadow-sm);
    padding: 2.25rem;
  }

  .privacy-header {
    border-bottom: 1px solid var(--border);
    padding-bottom: 1.25rem;
    margin-bottom: 1.5rem;
  }

  .eyebrow {
    margin: 0 0 0.35rem;
    font-size: 0.78rem;
    font-weight: 700;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    color: var(--brand-primary);
  }

  h1 {
    margin: 0 0 0.4rem;
    font-size: 1.75rem;
    color: var(--text);
  }

  .updated {
    margin: 0;
    font-size: 0.85rem;
    color: var(--text-muted);
  }

  .privacy-section {
    margin-bottom: 1.5rem;
  }

  h2 {
    margin: 0 0 0.55rem;
    font-size: 1.1rem;
    color: var(--text);
  }

  p,
  li {
    color: var(--text-muted);
    line-height: 1.6;
    font-size: 0.95rem;
  }

  ul {
    margin: 0.5rem 0 0.75rem;
    padding-left: 1.25rem;
  }

  li {
    margin-bottom: 0.35rem;
  }

  a {
    color: var(--brand-primary);
    text-decoration: none;
    font-weight: 500;
  }

  a:hover {
    text-decoration: underline;
  }

  .privacy-footer {
    margin-top: 2rem;
    padding-top: 1.25rem;
    border-top: 1px solid var(--border);
    display: flex;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 1rem;
    font-size: 0.92rem;
  }
</style>
