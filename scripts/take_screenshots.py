"""Capture Selenium screenshots of Travel App pages and components in desktop/mobile and light/dark mode."""

import os
import time
from pathlib import Path

from selenium import webdriver
from selenium.webdriver.chrome.options import Options
from selenium.webdriver.common.by import By
from selenium.webdriver.support import expected_conditions as EC
from selenium.webdriver.support.ui import WebDriverWait

BASE_URL = os.environ.get("APP_URL", "http://127.0.0.1:8089")
OUT_DIR = Path(__file__).resolve().parent.parent / "screenshots"


def set_color_scheme(driver: webdriver.Chrome, scheme: str) -> None:
    """Emulate OS prefers-color-scheme ('light' or 'dark') via Chrome DevTools Protocol."""
    driver.execute_cdp_cmd(
        "Emulation.setEmulatedMedia",
        {"features": [{"name": "prefers-color-scheme", "value": scheme}]},
    )


def set_viewport(driver: webdriver.Chrome, width: int, height: int, mobile: bool) -> None:
    """Set exact device viewport metrics via CDP (avoids flaky OS window resizing in headless Chrome)."""
    driver.execute_cdp_cmd(
        "Emulation.setDeviceMetricsOverride",
        {
            "width": width,
            "height": height,
            "deviceScaleFactor": 2 if mobile else 1,
            "mobile": mobile,
        },
    )


def js_click(driver: webdriver.Chrome, element) -> None:
    """Scroll into view and click via JS; immune to overlays, toasts, and animations."""
    driver.execute_script("arguments[0].scrollIntoView({block: 'center'});", element)
    driver.execute_script("arguments[0].click();", element)


def reset_trip_covered_nights(driver: webdriver.Chrome) -> None:
    """Clear any pre-existing covered nights so dismissal captures start from a clean slate.

    Repeated runs previously churned leftover covered nights (a failed run left one
    behind, which made the `covered-remove` wait in step 2f time out on the next
    run). Runs through the authenticated browser session via fetch so no extra
    HTTP client dependency is needed.
    """
    cleared = driver.execute_script(
        """
        return (async () => {
          const cleared = [];
          const res = await fetch('/api/trips', { credentials: 'same-origin' });
          if (!res.ok) return cleared;
          const data = await res.json();
          for (const trip of data.trips || []) {
            for (const date of trip.coveredNights || []) {
              await fetch(
                `/api/trips/${trip.id}/covered-nights/${encodeURIComponent(date)}`,
                { method: 'DELETE', credentials: 'same-origin' }
              );
              cleared.push(`${trip.id}:${date}`);
            }
          }
          return cleared;
        })();
        """
    )
    print(f"[screenshots] Reset covered-night state ({len(cleared)} cleared)")


def reset_profile_data(driver: webdriver.Chrome) -> None:
    """Delete the demo user's saved loyalty statuses and credit cards for repeatable captures."""
    cleared = driver.execute_script(
        """
        return (async () => {
          const cleared = { loyalty: 0, cards: 0 };
          const loyaltyRes = await fetch('/api/profile/loyalty', { credentials: 'same-origin' });
          if (loyaltyRes.ok) {
            const data = await loyaltyRes.json();
            for (const status of data.statuses || []) {
              const res = await fetch(`/api/profile/loyalty/${status.id}`, {
                method: 'DELETE',
                credentials: 'same-origin',
              });
              if (res.ok) cleared.loyalty += 1;
            }
          }
          const cardsRes = await fetch('/api/profile/cards', { credentials: 'same-origin' });
          if (cardsRes.ok) {
            const data = await cardsRes.json();
            for (const card of data.cards || []) {
              const res = await fetch(`/api/profile/cards/${card.id}`, {
                method: 'DELETE',
                credentials: 'same-origin',
              });
              if (res.ok) cleared.cards += 1;
            }
          }
          return cleared;
        })();
        """
    )
    print(f"[screenshots] Reset profile state ({cleared})")


def capture_profile_states(driver: webdriver.Chrome, wait: WebDriverWait, pages_dir: Path) -> None:
    """Capture populated profile, success/error toasts, and section load-failure retry state."""
    reset_profile_data(driver)

    driver.get(f"{BASE_URL}/profile")
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".profile-grid")))
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".loyalty-add-form")))
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".card-add-form")))

    def set_select(element, value: str) -> None:
        driver.execute_script(
            "arguments[0].value = arguments[1];"
            "arguments[0].dispatchEvent(new Event('change', { bubbles: true }));",
            element,
            value,
        )

    # Populate one airline loyalty status and one default travel card
    airline_select = driver.find_elements(By.CSS_SELECTOR, ".loyalty-add-form select")[0]
    set_select(airline_select, "BA")
    tier_select = driver.find_elements(By.CSS_SELECTOR, ".loyalty-add-form select")[1]
    set_select(tier_select, "Bronze")
    member_input = driver.find_element(
        By.CSS_SELECTOR, ".loyalty-add-form input[type='text']"
    )
    driver.execute_script(
        "arguments[0].value = '12345678';"
        "arguments[0].dispatchEvent(new Event('input', { bubbles: true }));",
        member_input,
    )
    js_click(driver, driver.find_element(By.CSS_SELECTOR, ".loyalty-add-form button[type='submit']"))
    wait.until(
        lambda d: any(
            "British Airways · Bronze" in el.text
            for el in d.find_elements(By.CSS_SELECTOR, ".saved-item")
        )
    )

    set_select(driver.find_element(By.CSS_SELECTOR, ".card-add-form select"), "chase_sapphire_reserve")
    js_click(driver, driver.find_element(By.CSS_SELECTOR, ".card-add-form button[type='submit']"))
    wait.until(
        lambda d: any(
            "Chase Sapphire Reserve" in el.text
            for el in d.find_elements(By.CSS_SELECTOR, ".saved-item")
        )
    )

    # 06b. Success toast stays fixed above mobile bottom nav while panels remain in place
    wait.until(
        EC.visibility_of_element_located((By.CSS_SELECTOR, ".toast-bar.toast-success"))
    )
    wait.until(
        EC.text_to_be_present_in_element(
            (By.CSS_SELECTOR, ".toast-bar.toast-success"), "Saved travel credit card to your profile."
        )
    )
    card_submit = driver.find_element(By.CSS_SELECTOR, ".card-add-form button[type='submit']")
    driver.execute_script("arguments[0].scrollIntoView({block: 'center'});", card_submit)
    driver.execute_script("window.scrollBy(0, -200);")
    time.sleep(0.2)
    driver.save_screenshot(str(pages_dir / "06b-profile-success-toast.png"))

    driver.execute_script("document.querySelector('.toast-close')?.click();")
    wait.until(lambda d: not d.find_elements(By.CSS_SELECTOR, ".toast-bar"))
    driver.execute_script("window.scrollTo(0, 0);")
    time.sleep(0.25)
    driver.save_screenshot(str(pages_dir / "06-profile-populated.png"))

    # 06c. Failed save renders clear error toast (danger icon, not green success checkmark)
    driver.execute_script(
        """
        window.__profileOrigFetch = window.fetch.bind(window);
        window.fetch = async (input, init) => {
          const url = typeof input === 'string' ? input : input.url;
          const method = ((init && init.method) || 'GET').toUpperCase();
          if (url.split('?')[0].endsWith('/api/profile/cards') && method === 'POST') {
            return new Response(JSON.stringify({ error: 'Injected screenshot failure' }), {
              status: 500,
              headers: { 'Content-Type': 'application/json' },
            });
          }
          return window.__profileOrigFetch(input, init);
        };
        """
    )
    card_submit = driver.find_element(By.CSS_SELECTOR, ".card-add-form button[type='submit']")
    driver.execute_script("arguments[0].scrollIntoView({block: 'center'});", card_submit)
    js_click(driver, card_submit)
    wait.until(EC.visibility_of_element_located((By.CSS_SELECTOR, ".toast-bar.toast-error")))
    wait.until(
        EC.text_to_be_present_in_element(
            (By.CSS_SELECTOR, ".toast-bar.toast-error"), "Could not save credit card."
        )
    )
    driver.execute_script("arguments[0].scrollIntoView({block: 'center'});", card_submit)
    driver.execute_script("window.scrollBy(0, -200);")
    time.sleep(0.2)
    driver.save_screenshot(str(pages_dir / "06c-profile-error-toast.png"))
    driver.execute_script(
        "if (window.__profileOrigFetch) {"
        "window.fetch = window.__profileOrigFetch;"
        "delete window.__profileOrigFetch;"
        "}"
    )
    driver.execute_script("document.querySelector('.toast-close')?.click();")
    wait.until(lambda d: not d.find_elements(By.CSS_SELECTOR, ".toast-bar"))

    # 06d. Failed profile loads show per-section error boxes with Retry instead of empty-state text
    load_fail_script = """
    (() => {
      const origFetch = window.fetch.bind(window);
      window.fetch = async (input, init) => {
        const url = typeof input === 'string' ? input : input.url;
        const method = ((init && init.method) || 'GET').toUpperCase();
        const path = url.split('?')[0];
        if (
          method === 'GET' &&
          (path.endsWith('/api/profile/loyalty') || path.endsWith('/api/profile/cards'))
        ) {
          return new Response(JSON.stringify({ error: 'Injected screenshot failure' }), {
            status: 500,
            headers: { 'Content-Type': 'application/json' },
          });
        }
        return origFetch(input, init);
      };
    })();
    """
    reg = driver.execute_cdp_cmd(
        "Page.addScriptToEvaluateOnNewDocument", {"source": load_fail_script}
    )
    try:
        driver.get(f"{BASE_URL}/profile")
        wait.until(
            lambda d: len(d.find_elements(By.CSS_SELECTOR, ".profile-grid .section-error")) >= 2
        )
        driver.execute_script("window.scrollTo(0, 0);")
        time.sleep(0.3)
        driver.save_screenshot(str(pages_dir / "06d-profile-load-error.png"))
    finally:
        driver.execute_cdp_cmd(
            "Page.removeScriptToEvaluateOnNewDocument", {"identifier": reg["identifier"]}
        )

    # Restore a clean demo profile for subsequent runs/passes
    driver.get(f"{BASE_URL}/profile")
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".profile-grid")))
    reset_profile_data(driver)


def capture_suite(
    driver: webdriver.Chrome,
    wait: WebDriverWait,
    pages_dir: Path,
    components_dir: Path | None = None,
) -> None:
    """Capture all pages (and optional components) into target directories."""
    pages_dir.mkdir(parents=True, exist_ok=True)
    if components_dir is not None:
        components_dir.mkdir(parents=True, exist_ok=True)

    # 1. Home / Flights page + Navbar & Footer components
    driver.get(f"{BASE_URL}/")
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, "header.top-nav")))
    time.sleep(0.5)
    driver.save_screenshot(str(pages_dir / "01-home-flights.png"))
    if components_dir is not None:
        driver.find_element(By.CSS_SELECTOR, "header.top-nav").screenshot(
            str(components_dir / "component-navbar.png")
        )
        driver.find_element(By.CSS_SELECTOR, "footer.app-footer").screenshot(
            str(components_dir / "component-footer.png")
        )

    # 1b-1d. Progressive search loading banner, live FlightClaw results, and Book Direct modal
    mock_script = """
    (() => {
      const origFetch = window.fetch.bind(window);
      let releaseResults = null;
      window.__releaseScreenshotResults = () => {
        if (releaseResults) releaseResults();
      };
      window.fetch = async (input, init) => {
        const url = typeof input === 'string' ? input : input.url;
        if (url.includes('/api/auth/flightclaw/status')) {
          return new Response(JSON.stringify({ connected: true, status: 'connected' }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          });
        }
        if (url.includes('/api/llm/flights/search')) {
          const encoder = new TextEncoder();
          let reqBody = {};
          try { reqBody = JSON.parse((init && init.body) || '{}'); } catch {}
          const isRoundTrip = Boolean(reqBody.returnDate);

          const intentObj = isRoundTrip
            ? { origin: 'JFK', destination: 'LHR', departureDate: '2027-06-10', returnDate: '2027-06-17', cabinClass: 'Economy', tripType: 'roundtrip', directOnly: false }
            : { origin: 'ORD', destination: 'JFK', departureDate: '2027-03-10', cabinClass: 'Economy', tripType: 'oneway', directOnly: false };
          const intentChunk = 'event: intent\\ndata: ' + JSON.stringify(intentObj) + '\\n\\n';
          const stageChunk = 'event: stage\\ndata: {"stage":"fetching","message":"Searching live fares and routes..."}\\n\\n';
          const resultsPayload = isRoundTrip ? {
            queryIntent: intentObj,
            results: [
              {
                id: 'off_rt_1',
                airline: 'Delta Air Lines',
                airlineCode: 'DL',
                flightNumber: 'DL 2',
                origin: 'JFK',
                originCity: 'New York',
                destination: 'LHR',
                destinationCity: 'London',
                departureDate: '2027-06-10',
                departureTime: '18:30',
                arrivalDate: '2027-06-11',
                arrivalTime: '06:45',
                duration: '7h 15m',
                stops: 0,
                legs: [
                  {
                    airline: 'Delta Air Lines',
                    airlineCode: 'DL',
                    flightNumber: 'DL 2',
                    origin: 'JFK',
                    originCity: 'New York',
                    destination: 'LHR',
                    destinationCity: 'London',
                    departureDate: '2027-06-10',
                    departureTime: '18:30',
                    arrivalDate: '2027-06-11',
                    arrivalTime: '06:45',
                    duration: '7h 15m',
                    stops: 0,
                  },
                  {
                    airline: 'Virgin Atlantic',
                    airlineCode: 'VS',
                    flightNumber: 'VS 11',
                    origin: 'LHR',
                    originCity: 'London',
                    destination: 'JFK',
                    destinationCity: 'New York',
                    departureDate: '2027-06-17',
                    departureTime: '10:15',
                    arrivalDate: '2027-06-17',
                    arrivalTime: '14:40',
                    duration: '8h 25m',
                    stops: 1,
                    stopAirports: ['BOS'],
                  },
                ],
                price: 642,
                currency: 'USD',
                cabinClass: 'Economy',
                bookingLink: 'https://www.kayak.com/flights/JFK-LHR/2027-06-10/2027-06-17',
                partnerUrl: 'https://www.kayak.com/flights/JFK-LHR/2027-06-10/2027-06-17',
                llmRecommendationReason: 'Lowest round-trip fare via FlightClaw (nonstop outbound, 1-stop return via BOS).',
                tags: ['Best', 'Cheapest'],
              },
              {
                id: 'off_rt_2',
                airline: 'British Airways',
                airlineCode: 'BA',
                flightNumber: 'BA 178',
                origin: 'JFK',
                originCity: 'New York',
                destination: 'LHR',
                destinationCity: 'London',
                departureDate: '2027-06-10',
                departureTime: '20:05',
                arrivalDate: '2027-06-11',
                arrivalTime: '08:10',
                duration: '7h 05m',
                stops: 0,
                legs: [
                  {
                    airline: 'British Airways',
                    airlineCode: 'BA',
                    flightNumber: 'BA 178',
                    origin: 'JFK',
                    originCity: 'New York',
                    destination: 'LHR',
                    destinationCity: 'London',
                    departureDate: '2027-06-10',
                    departureTime: '20:05',
                    arrivalDate: '2027-06-11',
                    arrivalTime: '08:10',
                    duration: '7h 05m',
                    stops: 0,
                  },
                  {
                    airline: 'British Airways',
                    airlineCode: 'BA',
                    flightNumber: 'BA 177',
                    origin: 'LHR',
                    originCity: 'London',
                    destination: 'JFK',
                    destinationCity: 'New York',
                    departureDate: '2027-06-17',
                    departureTime: '13:15',
                    arrivalDate: '2027-06-17',
                    arrivalTime: '16:10',
                    duration: '7h 55m',
                    stops: 0,
                  },
                ],
                price: 718,
                currency: 'USD',
                cabinClass: 'Economy',
                bookingLink: 'https://www.kayak.com/flights/JFK-LHR/2027-06-10/2027-06-17',
                partnerUrl: 'https://www.kayak.com/flights/JFK-LHR/2027-06-10/2027-06-17',
                llmRecommendationReason: 'Nonstop both ways on British Airways.',
                tags: ['Nonstop', 'Quickest'],
              },
            ],
            source: 'flightclaw',
            sourceNote: '',
            partnerUrl: 'https://www.kayak.com/flights/JFK-LHR/2027-06-10/2027-06-17',
          } : {
            queryIntent: intentObj,
            results: [
              {
                id: 'off_demo_1',
                airline: 'American Airlines',
                airlineCode: 'AA',
                flightNumber: 'AA 100',
                origin: 'ORD',
                originCity: 'Chicago',
                destination: 'JFK',
                destinationCity: 'New York',
                departureTime: '08:00',
                arrivalTime: '11:15',
                duration: '2h 15m',
                stops: 0,
                price: 220,
                currency: 'USD',
                cabinClass: 'Economy',
                bookingLink: 'https://www.kayak.com/flights/ORD-JFK/2027-03-10',
                partnerUrl: 'https://www.kayak.com/flights/ORD-JFK/2027-03-10',
                llmRecommendationReason: 'Lowest nonstop morning fare via FlightClaw.',
                tags: ['Best', 'Cheapest', 'Nonstop'],
              },
              {
                id: 'off_demo_2',
                airline: 'Delta Air Lines',
                airlineCode: 'DL',
                flightNumber: 'DL 412',
                origin: 'ORD',
                originCity: 'Chicago',
                destination: 'JFK',
                destinationCity: 'New York',
                departureTime: '13:30',
                arrivalTime: '16:50',
                duration: '2h 20m',
                stops: 0,
                price: 248,
                currency: 'USD',
                cabinClass: 'Economy',
                bookingLink: 'https://www.kayak.com/flights/ORD-JFK/2027-03-10',
                partnerUrl: 'https://www.kayak.com/flights/ORD-JFK/2027-03-10',
                llmRecommendationReason: 'Afternoon nonstop departure with strong on-time record.',
                tags: ['Nonstop'],
              },
            ],
            source: 'flightclaw',
            sourceNote: '',
            partnerUrl: 'https://www.kayak.com/flights/ORD-JFK/2027-03-10',
          };
          const expPayload = isRoundTrip ? {
            summary: 'Found 2 round-trip options from JFK to LHR (2027-06-10 – 2027-06-17).',
            reasoning: 'Delta / Virgin Atlantic is lowest at $642 USD; British Airways offers nonstop service both ways for $718 USD.',
            suggestedFollowUps: ['Filter to nonstop-only both ways', 'Compare Premium Economy fares'],
          } : {
            summary: 'Found 2 nonstop live options from ORD to JFK on 2027-03-10.',
            reasoning: 'American Airlines AA 100 offers the lowest nonstop fare at $220 USD.',
            suggestedFollowUps: ['Compare evening departures', 'Check return flights on 2027-03-14'],
          };
          const stream = new ReadableStream({
            async start(controller) {
              controller.enqueue(encoder.encode(intentChunk));
              controller.enqueue(encoder.encode(stageChunk));
              await new Promise((resolve) => { releaseResults = resolve; });
              controller.enqueue(encoder.encode('event: results\\ndata: ' + JSON.stringify(resultsPayload) + '\\n\\n'));
              controller.enqueue(encoder.encode('event: explanation\\ndata: ' + JSON.stringify(expPayload) + '\\n\\n'));
              controller.enqueue(encoder.encode('event: done\\ndata: ' + JSON.stringify({ ...resultsPayload, ...expPayload }) + '\\n\\n'));
              controller.close();
            },
          });
          return new Response(stream, {
            status: 200,
            headers: { 'Content-Type': 'text/event-stream; charset=utf-8' },
          });
        }
        return origFetch(input, init);
      };
    })();
    """
    reg = driver.execute_cdp_cmd("Page.addScriptToEvaluateOnNewDocument", {"source": mock_script})
    try:
        driver.get(f"{BASE_URL}/")
        wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".fc-status-pill.connected")))
        driver.find_element(By.CSS_SELECTOR, "#flight-origin").send_keys("ORD")
        driver.find_element(By.CSS_SELECTOR, "#flight-destination").send_keys("JFK")
        driver.execute_script(
            "const el = document.querySelector('#flight-depart'); el.value = '2027-03-10'; el.dispatchEvent(new Event('input', { bubbles: true }));"
        )
        js_click(driver, driver.find_element(By.CSS_SELECTOR, ".search-submit-btn"))

        progress_card = wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".search-progress-card")))
        driver.execute_script("arguments[0].scrollIntoView({block: 'center'});", progress_card)
        time.sleep(0.45)
        driver.save_screenshot(str(pages_dir / "01b-home-flight-search-loading.png"))
        if components_dir is not None:
            progress_card.screenshot(str(components_dir / "component-search-progress.png"))

        driver.execute_script("window.__releaseScreenshotResults && window.__releaseScreenshotResults();")
        first_card = wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".flight-card:not(.skeleton-itinerary)")))
        wait.until(lambda d: not d.find_elements(By.CSS_SELECTOR, ".badge-explaining"))
        driver.execute_script("arguments[0].scrollIntoView({block: 'center'});", first_card)
        time.sleep(0.35)
        driver.save_screenshot(str(pages_dir / "01c-home-flight-results.png"))
        if components_dir is not None:
            first_card.screenshot(str(components_dir / "component-flight-card.png"))

        checkout_btn = first_card.find_element(By.CSS_SELECTOR, ".flightclaw-checkout-btn")
        js_click(driver, checkout_btn)
        modal_card = wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".fc-modal-card")))
        time.sleep(0.25)
        driver.save_screenshot(str(pages_dir / "01d-home-flightclaw-checkout-modal.png"))
        if components_dir is not None:
            modal_card.screenshot(str(components_dir / "component-flightclaw-checkout-modal.png"))

        # 1e. Round-trip search results showing Outbound + Return legs stacked per card
        driver.get(f"{BASE_URL}/")
        wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".fc-status-pill.connected")))
        driver.find_element(By.CSS_SELECTOR, "#flight-origin").send_keys("JFK")
        driver.find_element(By.CSS_SELECTOR, "#flight-destination").send_keys("LHR")
        driver.execute_script(
            """
            const dep = document.querySelector('#flight-depart');
            dep.value = '2027-06-10';
            dep.dispatchEvent(new Event('input', { bubbles: true }));
            const ret = document.querySelector('#flight-return');
            ret.value = '2027-06-17';
            ret.dispatchEvent(new Event('input', { bubbles: true }));
            """
        )
        js_click(driver, driver.find_element(By.CSS_SELECTOR, ".search-submit-btn"))
        wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".search-progress-card")))
        driver.execute_script("window.__releaseScreenshotResults && window.__releaseScreenshotResults();")
        rt_card = wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".flight-card:not(.skeleton-itinerary) .has-multi-legs")))
        wait.until(lambda d: not d.find_elements(By.CSS_SELECTOR, ".badge-explaining"))
        rt_article = rt_card.find_element(By.XPATH, "./ancestor::article[contains(@class, 'flight-card')]")
        driver.execute_script("arguments[0].scrollIntoView({block: 'center'});", rt_article)
        time.sleep(0.35)
        driver.save_screenshot(str(pages_dir / "01e-home-flight-results-roundtrip.png"))
        if components_dir is not None:
            rt_article.screenshot(str(components_dir / "component-flight-card-roundtrip.png"))
    finally:
        driver.execute_cdp_cmd("Page.removeScriptToEvaluateOnNewDocument", {"identifier": reg["identifier"]})

    # 2. Manage Bookings page (unauthenticated auth gate)
    driver.get(f"{BASE_URL}/bookings")
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".auth-gate-card")))
    time.sleep(0.5)
    driver.save_screenshot(str(pages_dir / "02-bookings.png"))

    # 2b. Sign In modal opened from navbar (requires ENABLE_DEMO_LOGIN=true for 2c)
    driver.find_element(By.CSS_SELECTOR, "header.top-nav .signin-btn").click()
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".auth-modal")))
    time.sleep(0.3)
    driver.save_screenshot(str(pages_dir / "02b-bookings-auth-modal.png"))

    # 2c. Sign in with dev-only demo bypass (ENABLE_DEMO_LOGIN=true) and capture dashboard
    driver.find_element(By.CSS_SELECTOR, ".demo-login-btn").click()
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".bookings-page")))
    wait.until(lambda d: not d.find_elements(By.CSS_SELECTOR, ".loading-state"))
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".booking-card")))
    time.sleep(0.5)
    driver.save_screenshot(str(pages_dir / "02c-bookings-authenticated.png"))

    # Reset leftover covered-night state so 2f always starts from a clean slate
    reset_trip_covered_nights(driver)

    # 2d. Open booking details drawer/sheet (Amtrak Acela) and capture drawer + seatmap panel
    acela_cards = driver.find_elements(
        By.XPATH, "//div[contains(@class, 'booking-card')][contains(., 'AC-78921')]"
    )
    if acela_cards:
        acela_summary = acela_cards[0].find_element(By.CSS_SELECTOR, ".card-summary")
        driver.execute_script("arguments[0].scrollIntoView({block: 'center'});", acela_summary)
        acela_summary.click()
        drawer = wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".booking-drawer")))
        time.sleep(0.35)
        driver.save_screenshot(str(pages_dir / "02g-bookings-detail-drawer.png"))
        if components_dir is not None:
            drawer.screenshot(str(components_dir / "component-booking-drawer.png"))

        seatmap = wait.until(
            EC.presence_of_element_located((By.CSS_SELECTOR, ".booking-drawer .seatmap-panel"))
        )
        driver.execute_script("arguments[0].scrollIntoView({block: 'center'});", seatmap)
        time.sleep(0.25)
        driver.save_screenshot(str(pages_dir / "02d-bookings-seatmap.png"))
        if components_dir is not None:
            seatmap.screenshot(str(components_dir / "component-seatmap-panel.png"))

        drawer.find_element(By.CSS_SELECTOR, ".drawer-close-btn").click()
        wait.until(lambda d: not d.find_elements(By.CSS_SELECTOR, ".booking-drawer"))
        driver.execute_script("window.scrollTo(0, 0);")

    # 2h. Round-trip modal showing Outbound (Leg 1) + Return (Leg 2) clearly side-by-side in flow
    add_btn = driver.find_element(By.CSS_SELECTOR, "header.bookings-header .action-btn-primary")
    js_click(driver, add_btn)
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".modal-card")))
    rt_btn = driver.find_element(By.XPATH, "//button[contains(@class, 'trip-type-btn')][contains(., 'Round-trip')]")
    js_click(driver, rt_btn)
    leg2 = wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".extra-legs-section .extra-leg-card")))
    driver.find_element(By.CSS_SELECTOR, ".leg-editor-card input[placeholder*='Delta']").send_keys("American Airlines")
    driver.find_element(By.CSS_SELECTOR, ".leg-editor-card input[placeholder*='JFK, NYP']").send_keys("ORD")
    driver.find_element(By.CSS_SELECTOR, ".leg-editor-card input[placeholder*='LHR, WAS']").send_keys("LGA")
    js_click(driver, leg2.find_element(By.CSS_SELECTOR, ".btn-mirror-route"))
    driver.execute_script("arguments[0].scrollIntoView({block: 'center'});", leg2)
    time.sleep(0.25)
    driver.save_screenshot(str(pages_dir / "02h-bookings-roundtrip-modal.png"))
    if components_dir is not None:
        driver.find_element(By.CSS_SELECTOR, ".modal-card").screenshot(
            str(components_dir / "component-roundtrip-modal.png")
        )
    js_click(driver, driver.find_element(By.CSS_SELECTOR, ".modal-card .close-btn"))
    wait.until(lambda d: not d.find_elements(By.CSS_SELECTOR, ".modal-card"))

    # 2e. Trips & Timeline view (grouped trips, alert banners, and day-by-day timeline)
    driver.execute_script("window.scrollTo(0, 0);")
    driver.find_element(
        By.XPATH, "//button[@role='tab'][contains(., 'Trips & Timeline')]"
    ).click()
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".trip-card")))
    time.sleep(0.5)

    # Focus the trip with alerts + uncovered-night dismissal controls to exercise the PR's new UI
    alert_trip_cards = driver.find_elements(
        By.XPATH,
        "//article[contains(@class, 'trip-card')][.//button[contains(@class, 'btn-dismiss-night')]]",
    )
    trip_card = alert_trip_cards[0] if alert_trip_cards else driver.find_element(
        By.CSS_SELECTOR, ".trip-card"
    )
    driver.execute_script(
        "arguments[0].scrollIntoView({block: 'start'}); window.scrollBy(0, -80);",
        trip_card,
    )
    time.sleep(0.3)
    driver.save_screenshot(str(pages_dir / "02e-bookings-trips-timeline.png"))
    if components_dir is not None:
        trip_card.screenshot(str(components_dir / "component-trip-card.png"))

    # 2f. Dismiss an uncovered night to capture covered-night persistence UI, then undo it
    dismiss_btn = trip_card.find_element(By.CSS_SELECTOR, ".btn-dismiss-night")
    js_click(driver, dismiss_btn)
    wait.until(
        lambda d: trip_card.find_elements(By.CSS_SELECTOR, ".covered-nights-row")
    )
    time.sleep(0.3)
    driver.save_screenshot(str(pages_dir / "02f-bookings-trips-timeline-covered-night.png"))
    js_click(driver, trip_card.find_element(By.CSS_SELECTOR, ".covered-remove"))
    wait.until(
        lambda d: not trip_card.find_elements(By.CSS_SELECTOR, ".covered-nights-row")
    )
    driver.execute_script("window.scrollTo(0, 0);")

    # 6. Profile page states: populated, fixed success/error toasts, and load-failure retry
    capture_profile_states(driver, wait, pages_dir)

    # Sign out so subsequent passes start unauthenticated
    driver.find_element(By.CSS_SELECTOR, "header.top-nav .user-pill").click()
    wait.until(
        EC.presence_of_element_located((By.CSS_SELECTOR, ".account-dropdown .dropdown-item.danger"))
    )
    driver.find_element(By.CSS_SELECTOR, ".account-dropdown .dropdown-item.danger").click()
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".auth-gate-card")))

    # 3. Route Finder page (initial)
    driver.get(f"{BASE_URL}/route-finder")
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".chat-card")))
    time.sleep(0.4)
    driver.save_screenshot(str(pages_dir / "03-route-finder.png"))

    # 4. Route Finder page (after asking a sample question)
    chat_input = driver.find_element(By.CSS_SELECTOR, ".chat-input")
    driver.execute_script("arguments[0].scrollIntoView({block: 'center'});", chat_input)
    chat_input.send_keys("Best way from NYC to Boston without flying?")
    send_btn = driver.find_element(By.CSS_SELECTOR, ".send-btn")
    driver.execute_script("arguments[0].scrollIntoView({block: 'center'});", send_btn)
    send_btn.click()
    wait.until(
        lambda d: d.find_elements(By.CSS_SELECTOR, ".message-row.assistant .option-card")
    )
    time.sleep(0.2)
    driver.execute_script(
        "arguments[0].scrollIntoView({block: 'center'});",
        driver.find_elements(By.CSS_SELECTOR, ".message-row.assistant")[-1],
    )
    driver.save_screenshot(str(pages_dir / "04-route-finder-chat.png"))
    if components_dir is not None:
        driver.find_element(By.CSS_SELECTOR, ".chat-card").screenshot(
            str(components_dir / "component-route-chat-card.png")
        )

    # 4b. Route Finder rejects a single-city match and keeps latest reply in view
    chat_input = driver.find_element(By.CSS_SELECTOR, ".chat-input")
    chat_input.clear()
    chat_input.send_keys("Tokyo to London?")
    send_btn = driver.find_element(By.CSS_SELECTOR, ".send-btn")
    driver.execute_script("arguments[0].scrollIntoView({block: 'center'});", send_btn)
    send_btn.click()
    wait.until(
        lambda d: len(d.find_elements(By.CSS_SELECTOR, ".message-row.assistant")) >= 3
        and "not an AI service"
        in d.find_elements(By.CSS_SELECTOR, ".message-row.assistant")[-1].text
    )
    time.sleep(0.2)
    driver.execute_script(
        "arguments[0].scrollIntoView({block: 'center'});",
        driver.find_elements(By.CSS_SELECTOR, ".message-row.assistant")[-1],
    )
    driver.save_screenshot(str(pages_dir / "04b-route-finder-unmatched-route.png"))

    # 5. Unknown route (catch-all)
    driver.get(f"{BASE_URL}/this-page-does-not-exist")
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, "main.page-content")))
    time.sleep(0.4)
    driver.save_screenshot(str(pages_dir / "05-not-found.png"))


def main() -> None:
    OUT_DIR.mkdir(parents=True, exist_ok=True)

    options = Options()
    options.add_argument("--headless=new")
    options.add_argument("--no-sandbox")
    options.add_argument("--disable-dev-shm-usage")
    options.add_argument("--window-size=1440,900")

    driver = webdriver.Chrome(options=options)
    wait = WebDriverWait(driver, 10)

    viewports = [
        ("desktop", 1440, 900, False, True),
        ("mobile", 390, 844, True, False),
    ]
    themes = [
        ("light-mode", "light"),
        ("dark-mode", "dark"),
    ]

    try:
        for viewport_name, width, height, is_mobile, capture_components in viewports:
            set_viewport(driver, width, height, is_mobile)
            for theme_name, scheme in themes:
                set_color_scheme(driver, scheme)
                pages_dir = OUT_DIR / viewport_name / theme_name / "pages"
                components_dir = (
                    OUT_DIR / viewport_name / theme_name / "components"
                    if capture_components
                    else None
                )
                capture_suite(driver, wait, pages_dir, components_dir)

        print(f"Saved desktop and mobile light/dark screenshots to {OUT_DIR}")
    finally:
        driver.quit()


if __name__ == "__main__":
    main()
