import type { CSSProperties } from 'react'

// Radii and sizes are percentages of the scene. Compress the distances and
// orbital periods so the inner planets are still distinct on a phone.
const planets = [
  { name: 'mercury', radius: 9,  size: 1.35, phase: 224, period: 42 },
  { name: 'venus',   radius: 13, size: 2.35, phase: 28,  period: 64 },
  { name: 'earth',   radius: 17, size: 3.3,  phase: 132, period: 94 },
  { name: 'mars',    radius: 21, size: 2.1,  phase: 270, period: 124 },
  { name: 'jupiter', radius: 28, size: 7.3,  phase: 193, period: 188 },
  { name: 'saturn',  radius: 35, size: 5.6,  phase: 352, period: 246 },
  { name: 'uranus',  radius: 42, size: 3.6,  phase: 79,  period: 310 },
  { name: 'neptune', radius: 49, size: 3.4,  phase: 241, period: 398 },
]

export function SolarSystem() {
  return <div className="solar-system" aria-hidden="true">
    <div className="solar-plane">
      <svg className="solar-tracks" viewBox="-50 -50 100 100" fill="none">
        {planets.map(({ name, radius }) => <circle key={name} r={radius} vectorEffect="non-scaling-stroke" />)}
        <g className="asteroid-belt" strokeLinecap="round">
          <circle r="23" strokeDasharray=".01 1.3 .01 2 .01 .68" />
          <circle r="23.7" strokeDasharray=".01 .74 .01 1.4 .01 .5 .01 2" />
          <circle r="24.4" strokeDasharray=".01 2.8 .01 .94 .01 1.1" />
        </g>
      </svg>
      {planets.map(({ name, radius, size, phase, period }) => (
        <div key={name} className="solar-position" style={{
          '--radius': radius + 'cqw',
          '--diameter': size + 'cqw',
          '--phase': phase + 'deg',
          '--period': period + 's',
        } as CSSProperties}>
          <div className={`planet planet-${name}`} />
        </div>
      ))}
    </div>
    <div className="solar-sun" />
  </div>
}

export function Sky() {
  return <div className="site-sky" aria-hidden="true">
    <SolarSystem />
  </div>
}
