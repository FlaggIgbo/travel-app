<script lang="ts">
  const lastUpdated = 'December 8, 2026';
</script>

<svelte:head>
  <title>Privacy Policy | Travel App</title>
  <meta
    name="description"
    content="Privacy policy explaining how Travel App (trip.sarl) handles Google and GitHub sign-in data and user bookings."
  />
</svelte:head>

<div class="privacy-page">
  <div class="privacy-card">
    <div class="privacy-header">
      <h1>Privacy Policy: How Travel App Handles Your Data</h1>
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
      <a href="/" class="back-link">Back to Flight Search</a>
      <a href="/bookings" class="back-link">Manage Bookings</a>
    </div>
  </div>
</div>

<style>
  .privacy-page {
    max-width: 820px;
    margin: var(--space-xl) auto;
    padding: 0 var(--space-md);
  }

  .privacy-card {
    background: var(--color-paper-3);
    border: var(--rule-bar) solid var(--color-ink);
    border-radius: var(--radius-card);
    padding: var(--space-xl);
  }

  .privacy-header {
    border-bottom: var(--rule-bar) solid var(--color-ink);
    padding-bottom: var(--space-md);
    margin-bottom: var(--space-lg);
  }

  h1 {
    margin: 0 0 var(--space-xs);
    font-size: var(--text-xl);
    color: var(--color-ink);
  }

  .updated {
    margin: 0;
    font-size: var(--text-xs);
    color: var(--color-muted);
  }

  .privacy-section {
    margin-bottom: var(--space-lg);
  }

  h2 {
    margin: 0 0 var(--space-xs);
    font-size: var(--text-md);
    color: var(--color-ink);
  }

  p,
  li {
    color: var(--color-ink-2);
    line-height: 1.6;
    font-size: var(--text-sm);
    max-width: 65ch;
  }

  ul {
    margin: var(--space-xs) 0 var(--space-sm);
    padding-left: var(--space-lg);
  }

  li {
    margin-bottom: var(--space-2xs);
  }

  a {
    color: var(--color-accent);
    text-decoration: underline;
    text-underline-offset: 0.16em;
    font-weight: 500;
  }

  @media (hover: hover) {
    a:hover {
      color: var(--color-accent-hover);
    }
  }

  .privacy-footer {
    margin-top: var(--space-xl);
    padding-top: var(--space-md);
    border-top: var(--rule-bar) solid var(--color-ink);
    display: flex;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: var(--space-md);
    font-size: var(--text-sm);
  }
</style>
