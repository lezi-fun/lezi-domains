export default function Loading() {
  return <section className="container loading-shell" role="status" aria-label="加载中">
    <svg className="l-loader" viewBox="0 0 64 64" width="64" height="64" aria-hidden="true">
      <defs>
        <linearGradient id="l-loader-gradient" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0" stopColor="#2e9bff" />
          <stop offset="1" stopColor="#2ee6a8" />
        </linearGradient>
      </defs>
      <path className="l-loader-track" d="M22 8v40h34" fill="none" strokeWidth="10" strokeLinecap="round" strokeLinejoin="round" />
      <path className="l-loader-stroke" d="M22 8v40h34" fill="none" stroke="url(#l-loader-gradient)" strokeWidth="10" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  </section>
}
