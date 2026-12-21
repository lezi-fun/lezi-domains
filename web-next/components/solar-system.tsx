import type { CSSProperties } from 'react'

// Compress *ratios*, not wall time. Inner planets lap outer planets; the gas giants
// spin faster than Earth. Diameters and distances are deliberately illustrative.
const planets = [
  { name: 'mercury', orbitYears: .241, dayHours: 1407.6, radius: 9.6, size: 1.6, phase: 157 },
  { name: 'venus', orbitYears: .615, dayHours: -5832.5, radius: 14.1, size: 2.7, phase: 29 },
  { name: 'earth', orbitYears: 1, dayHours: 23.93, radius: 18.8, size: 3.9, phase: 212 },
  { name: 'mars', orbitYears: 1.881, dayHours: 24.62, radius: 23.1, size: 2.2, phase: 292 },
  { name: 'jupiter', orbitYears: 11.86, dayHours: 9.93, radius: 29.6, size: 8.5, phase: 325 },
  { name: 'saturn', orbitYears: 29.45, dayHours: 10.7, radius: 37.2, size: 6.8, phase: 174 },
  { name: 'uranus', orbitYears: 84, dayHours: -17.2, radius: 43.7, size: 3.5, phase: 82 },
  { name: 'neptune', orbitYears: 164.8, dayHours: 16.11, radius: 49.2, size: 3.4, phase: 231 },
] as const

const frames = 72

function styleFor(p: (typeof planets)[number], index: number): CSSProperties {
  const orbit = 28 * p.orbitYears ** .30
  const spin = Math.min(42, 9 * (Math.abs(p.dayHours) / 23.93) ** .35)
  // Negative delays put the first moving frame at the same angle as the static scene.
  return {
    '--radius': p.radius + 'cqw', '--diameter': p.size + 'cqw', '--phase': p.phase + 'deg',
    '--orbit': orbit.toFixed(3) + 's', '--orbital-offset': (-orbit * p.phase / 360).toFixed(3) + 's',
    '--spin': spin.toFixed(3) + 's', '--spin-direction': p.dayHours < 0 ? 'reverse' : 'normal',
    // The buffered even frames advance one sample in the direction of spin.
    '--spin-sign': p.dayHours < 0 ? -1 : 1,
    '--spin-offset': (-spin * (index + 1) / 12).toFixed(3) + 's',
    '--light-start': (-100 * Math.floor(p.phase / 360 * frames) / frames) + '%',
    '--spin-start': (-100 * ((p.dayHours < 0 ? frames - (index + 1) * 6 : (index + 1) * 6) % frames) / frames) + '%',
    '--surface-map': `url(/brand/solar/${p.name}.webp)`,
  } as CSSProperties
}

export function Sky() {
  // A single ordinary DOM tree belongs to the root layout, not a keyed page or an OAuth overlay.
  return <div id="feok-sky" className="site-sky" aria-hidden="true">
    <div className="sky-field" />
    <div className="solar-camera">
      <div className="solar-system">
        <div className="solar-haze" />
        <div className="solar-plane">
          <svg className="solar-tracks" viewBox="-50 -50 100 100" fill="none">
            {planets.map(p => <circle key={p.name} r={p.radius} vectorEffect="non-scaling-stroke" />)}
            <g className="asteroid-belt" strokeLinecap="round">
              <circle r="25.2" strokeDasharray=".01 .85 .01 2.64 .01 1.43"/>
              <circle r="26" strokeDasharray=".01 2.31 .01 .64 .01 4.32 .01 .77"/>
            </g>
          </svg>
          {planets.map((p, i) => <div key={p.name} className="solar-position" style={styleFor(p, i)}>
            <div className={`solar-body planet-${p.name}`}>
              {p.name === 'saturn' && <div className="saturn-ring ring-far" />}
              <div className="planet-disc">
                <div className="planet-surface" /><div className="sunlight" />
              </div>
              {p.name === 'saturn' && <div className="saturn-ring ring-near" />}
            </div>
          </div>)}
        </div>
        <div className="solar-sun"><div className="planet-disc"><div className="planet-surface" /></div></div>
      </div>
    </div>
  </div>
}
