"""Capture Selenium screenshots of Travel App pages and components in light and dark mode."""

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


def capture_suite(driver: webdriver.Chrome, wait: WebDriverWait, suffix: str = "") -> None:
    """Capture all pages and key components with an optional filename suffix."""
    # 1. Home / Flights page + Navbar & Footer components
    driver.get(f"{BASE_URL}/")
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, "header.top-nav")))
    time.sleep(0.5)
    driver.save_screenshot(str(OUT_DIR / f"01-home-flights{suffix}.png"))
    driver.find_element(By.CSS_SELECTOR, "header.top-nav").screenshot(
        str(OUT_DIR / f"component-navbar{suffix}.png")
    )
    driver.find_element(By.CSS_SELECTOR, "footer.app-footer").screenshot(
        str(OUT_DIR / f"component-footer{suffix}.png")
    )

    # 2. Manage Bookings page (unauthenticated auth gate)
    driver.get(f"{BASE_URL}/bookings")
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".auth-gate-card")))
    time.sleep(0.5)
    driver.save_screenshot(str(OUT_DIR / f"02-bookings{suffix}.png"))

    # 2b. Sign In modal opened from navbar (requires ENABLE_DEMO_LOGIN=true for 2c)
    driver.find_element(By.CSS_SELECTOR, "header.top-nav .signin-btn").click()
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".auth-modal")))
    time.sleep(0.3)
    driver.save_screenshot(str(OUT_DIR / f"02b-bookings-auth-modal{suffix}.png"))

    # 2c. Sign in with dev-only demo bypass (ENABLE_DEMO_LOGIN=true) and capture dashboard
    driver.find_element(By.CSS_SELECTOR, ".demo-login-btn").click()
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".bookings-page")))
    time.sleep(0.8)
    driver.save_screenshot(str(OUT_DIR / f"02c-bookings-authenticated{suffix}.png"))

    # Sign out so subsequent dark/light passes start unauthenticated
    driver.find_element(By.CSS_SELECTOR, "header.top-nav .user-pill").click()
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".account-dropdown .dropdown-item.danger")))
    driver.find_element(By.CSS_SELECTOR, ".account-dropdown .dropdown-item.danger").click()
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".auth-gate-card")))

    # 3. Route Finder page (initial)
    driver.get(f"{BASE_URL}/route-finder")
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, ".chat-card")))
    time.sleep(0.4)
    driver.save_screenshot(str(OUT_DIR / f"03-route-finder{suffix}.png"))

    # 4. Route Finder page (after asking AI a question)
    chat_input = driver.find_element(By.CSS_SELECTOR, ".chat-input")
    chat_input.send_keys("Best way from NYC to Boston without flying?")
    driver.find_element(By.CSS_SELECTOR, ".send-btn").click()
    time.sleep(0.6)
    driver.save_screenshot(str(OUT_DIR / f"04-route-finder-chat{suffix}.png"))
    driver.find_element(By.CSS_SELECTOR, ".chat-card").screenshot(
        str(OUT_DIR / f"component-route-chat-card{suffix}.png")
    )

    # 5. Unknown route (catch-all)
    driver.get(f"{BASE_URL}/this-page-does-not-exist")
    wait.until(EC.presence_of_element_located((By.CSS_SELECTOR, "main.page-content")))
    time.sleep(0.4)
    driver.save_screenshot(str(OUT_DIR / f"05-not-found{suffix}.png"))


def main() -> None:
    OUT_DIR.mkdir(parents=True, exist_ok=True)

    options = Options()
    options.add_argument("--headless=new")
    options.add_argument("--no-sandbox")
    options.add_argument("--disable-dev-shm-usage")
    options.add_argument("--window-size=1440,900")

    driver = webdriver.Chrome(options=options)
    wait = WebDriverWait(driver, 10)

    try:
        set_color_scheme(driver, "light")
        capture_suite(driver, wait, suffix="")

        set_color_scheme(driver, "dark")
        capture_suite(driver, wait, suffix="-dark")

        print(f"Saved light and dark screenshots to {OUT_DIR}")
    finally:
        driver.quit()


if __name__ == "__main__":
    main()
