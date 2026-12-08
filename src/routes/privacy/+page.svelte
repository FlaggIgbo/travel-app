<script lang="ts">
  const lastUpdated = 'December 8, 2026';
</script>

<svelte:head>
  <title>Privacy Policy — Travel App</title>
  <meta
    name="description"
    content="Privacy policy explaining how Travel App (trip.sarl) handles Google and GitHub sign-in data and user bookings."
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
      <h2>1. Information We Collect</h2>
      <p>
        You can use Flight Search and Route Finder without creating an account. When you sign in to
        Manage Bookings using <strong>Google</strong> or <strong>GitHub</strong> OAuth, we request
        only minimal identity scopes (<code>openid email profile</code> for Google;
        <code>read:user user:email</code> for GitHub) and store:
      </p>
      <ul>
        <li>Your verified email address, display name, and profile avatar URL.</li>
        <li>Your immutable provider account identifier (Google <code>sub</code> or GitHub user ID) to link sign-ins safely.</li>
        <li>Travel bookings and notes you explicitly create or save in Manage Bookings.</li>
      </ul>
      <p>
        We do <strong>not</strong> collect passwords, and we do <strong>not</strong> store your
        Google or GitHub OAuth access tokens or refresh tokens after sign-in completes.
      </p>
    </section>

    <section class="privacy-section">
      <h2>2. How We Use Your Information</h2>
      <ul>
        <li>To authenticate your session via an <code>HttpOnly</code> session cookie (<code>travel_session</code>).</li>
        <li>To display and scope your saved travel bookings exclusively to your account.</li>
      </ul>
      <p>
        We do not sell, rent, or share your personal information with third-party advertisers or data brokers.
      </p>
    </section>

    <section class="privacy-section">
      <h2>3. Sessions &amp; Security</h2>
      <p>
        Signed-in sessions use random, opaque session identifiers stored server-side with a 7-day
        expiration and are invalidated immediately when you click <strong>Sign Out</strong>.
      </p>
    </section>

    <section class="privacy-section">
      <h2>4. Data Deletion &amp; Contact</h2>
      <p>
        You can delete individual bookings anytime from <a href="/bookings">Manage Bookings</a>. To
        request full deletion of your user profile and associated OAuth links, email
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
