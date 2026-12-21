# Frontend Screenshot Baselines

This directory contains Selenium visual snapshots of Travel App pages and components across desktop and mobile viewports in light and dark mode.

## Directory Structure

```
screenshots/
├── desktop/              # Desktop (1440×900) snapshots
│   ├── light-mode/
│   │   ├── components/   # Isolated UI component snapshots
│   │   └── pages/        # Desktop viewport page snapshots across routes
│   └── dark-mode/
│       ├── components/   # Dark-mode isolated UI component snapshots
│       └── pages/        # Dark-mode desktop viewport page snapshots
└── mobile/               # Mobile (390×844) snapshots
    ├── light-mode/
    │   └── pages/        # Mobile viewport page snapshots across routes
    └── dark-mode/
        └── pages/        # Dark-mode mobile viewport page snapshots
```

## Regenerating

```bash
make screenshots
# or directly:
./scripts/update_screenshots.sh
```
