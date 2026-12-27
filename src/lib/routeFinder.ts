export interface RouteOption {
  mode: string;
  summary: string;
  duration: string;
  estimatedCost: string;
}

export interface RouteReply {
  matched: boolean;
  text: string;
  options: RouteOption[];
}

interface SampleRoute {
  origin: CityId;
  destination: CityId;
  text: string;
  options: RouteOption[];
}

type CityId = 'nyc' | 'boston' | 'paris' | 'london' | 'seattle' | 'vancouver';

const CITY_ALIASES: Record<CityId, string[]> = {
  nyc: ['nyc', 'new york', 'new york city', 'manhattan', 'jfk', 'lga', 'ewr'],
  boston: ['boston', 'logan'],
  paris: ['paris', 'charles de gaulle', 'cdg', 'ory'],
  london: ['london', 'heathrow', 'gatwick', 'lhr', 'lgw'],
  seattle: ['seattle', 'sea tac', 'seatac'],
  vancouver: ['vancouver', 'yvr']
};

const SAMPLE_ROUTES: SampleRoute[] = [
  {
    origin: 'nyc',
    destination: 'boston',
    text: 'For New York to Boston, rail is usually the smoothest city-center option, while intercity buses offer the lowest fare:',
    options: [
      {
        mode: 'Train (Amtrak Acela / Northeast Regional)',
        summary: 'NY Penn Station → Boston South Station (direct)',
        duration: '3h 40m – 4h 15m',
        estimatedCost: '$58 – $175'
      },
      {
        mode: 'Bus (FlixBus / Greyhound)',
        summary: 'Midtown / Port Authority → Boston South Station',
        duration: '4h 30m – 5h 15m',
        estimatedCost: '$22 – $45'
      },
      {
        mode: 'Flight (Delta / JetBlue)',
        summary: 'JFK or LGA → BOS (plus airport security & transfers)',
        duration: '1h 15m flight (~3h 30m door-to-door)',
        estimatedCost: '$115 – $240'
      }
    ]
  },
  {
    origin: 'paris',
    destination: 'london',
    text: 'For Paris to London, Eurostar through the Channel Tunnel is fastest door-to-door:',
    options: [
      {
        mode: 'Train (Eurostar)',
        summary: 'Paris Gare du Nord → London St Pancras Intl',
        duration: '2h 16m',
        estimatedCost: '$85 – $210'
      },
      {
        mode: 'Flight',
        summary: 'CDG / ORY → LHR / LGW',
        duration: '1h 20m flight (~4h door-to-door)',
        estimatedCost: '$95 – $230'
      },
      {
        mode: 'Coach + Ferry / Tunnel',
        summary: 'Paris Bercy → London Victoria Coach Station',
        duration: '7h 30m – 9h',
        estimatedCost: '$35 – $65'
      }
    ]
  },
  {
    origin: 'seattle',
    destination: 'vancouver',
    text: 'Here are the main sample routing options between Seattle and Vancouver:',
    options: [
      {
        mode: 'Train (Amtrak Cascades)',
        summary: 'King Street Station → Pacific Central Station (coastal route)',
        duration: '4h 00m',
        estimatedCost: '$42 – $75'
      },
      {
        mode: 'Bus (FlixBus / Greyhound)',
        summary: 'Seattle Downtown → Vancouver Pacific Central',
        duration: '3h 45m – 4h 30m',
        estimatedCost: '$28 – $48'
      },
      {
        mode: 'Flight',
        summary: 'SEA → YVR (nonstop)',
        duration: '55m flight (~3h door-to-door)',
        estimatedCost: '$140 – $260'
      }
    ]
  }
];

const UNMATCHED_REPLY: RouteReply = {
  matched: false,
  text: 'I can\'t match that question to a built-in sample route. This is not an AI service — try one of the sample questions above, or search flights for live results.',
  options: []
};

function normalizeText(value: string): string {
  return value
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, ' ')
    .trim();
}

function citiesIn(phrase: string): Set<CityId> {
  const normalized = ` ${normalizeText(phrase)} `;
  const found = new Set<CityId>();

  for (const [city, aliases] of Object.entries(CITY_ALIASES) as [CityId, string[]][]) {
    if (aliases.some((alias) => normalized.includes(` ${alias} `))) {
      found.add(city);
    }
  }

  return found;
}

function extractEndpoints(question: string): [string, string] | null {
  const normalized = normalizeText(question);

  const between = normalized.match(/\bbetween\s+(.+?)\s+and\s+(.+)/);
  if (between) return [between[1], between[2]];

  const fromTo = normalized.match(/\bfrom\s+(.+?)\s+to\s+(.+)/);
  if (fromTo) return [fromTo[1], fromTo[2]];

  const stripped = normalized
    .replace(/^(?:what s the |what is the |whats the )?(?:best|cheapest|fastest)\s+(?:way|route|option)\s+(?:to\s+get\s+)?/, '')
    .replace(/^how\s+(?:do\s+i|can\s+i)\s+(?:get|go)\s+/, '')
    .replace(/^how\s+to\s+get\s+/, '');

  const idx = stripped.indexOf(' to ');
  if (idx !== -1) {
    return [stripped.slice(0, idx), stripped.slice(idx + 4)];
  }

  return null;
}

function matchSampleRoute(question: string): SampleRoute | null {
  const endpoints = extractEndpoints(question);
  if (!endpoints) return null;

  const origins = citiesIn(endpoints[0]);
  const destinations = citiesIn(endpoints[1]);

  // Require exactly one recognized city on each side of the route. This prevents
  // questions like "Tokyo to London" or "LA to New York" from borrowing a
  // canned route just because one city name appears in the question.
  if (origins.size !== 1 || destinations.size !== 1) return null;

  const origin = [...origins][0];
  const destination = [...destinations][0];
  return SAMPLE_ROUTES.find((route) => route.origin === origin && route.destination === destination) ?? null;
}

export function lookupSampleRoute(question: string): RouteReply {
  const route = matchSampleRoute(question);
  if (!route) {
    return { ...UNMATCHED_REPLY, options: [] };
  }

  return {
    matched: true,
    text: route.text,
    options: route.options
  };
}
