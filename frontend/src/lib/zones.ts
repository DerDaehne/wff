import type { RideStatement } from './rides';

/** One heart-rate band with the time spent in it. */
export interface Zone {
	key: string;
	name: string;
	meaning: string;
	seconds: number;
	share: number;
}

export interface ZoneDistribution {
	zones: Zone[];
	total_seconds: number;
	statements: RideStatement[];
	/** Zones from an observed maximum heart rate, not a threshold test: a looser stand-in the UI must name. */
	assumed?: boolean;
}

export const emptyZones: ZoneDistribution = { zones: [], total_seconds: 0, statements: [] };

/** A band's key and share: the trimmed view a list row needs, without names and meanings. */
export interface ZoneShare {
	key: string;
	share: number;
}

export interface ZoneShares {
	zones: ZoneShare[];
	/** Same meaning as ZoneDistribution.assumed. */
	assumed?: boolean;
}

/** Band names by key as the backend's analyze/zones.go has them: a list row gets only keys and shares. */
const zoneNames: Record<string, string> = {
	recovery: 'Ganz locker',
	endurance: 'Grundlage',
	tempo: 'Zügig',
	threshold: 'Schwelle',
	vo2: 'Ganz hart'
};

/** Each band's colour code, cool to warm: `--rk-series-N` in app.css, `data-rk-code` on a Rekta tag. */
export const zoneCode: Record<string, number> = {
	recovery: 1,
	endurance: 2,
	tempo: 3,
	threshold: 4,
	vo2: 5
};

/** The ride's main band and its share at threshold or harder, in words: "meist Grundlage · 12 % hart". */
export function zoneCharacter(z: ZoneShares): string {
	const main = z.zones.reduce((a, b) => (b.share > a.share ? b : a));
	const hard = z.zones
		.filter((x) => x.key === 'threshold' || x.key === 'vo2')
		.reduce((sum, x) => sum + x.share, 0);
	const name = zoneNames[main.key] ?? main.key;
	return hard >= 0.05 ? `meist ${name} · ${Math.round(hard * 100)} % hart` : `meist ${name}`;
}
