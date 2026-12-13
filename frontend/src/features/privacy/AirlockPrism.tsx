import { useId } from "react";

export function AirlockPrism() {
  const id = useId();
  return (
    <svg className="pv-prism" viewBox="0 0 84 76" aria-hidden="true">
      <defs>
        <linearGradient id={`${id}-glass`} x1=".12" y1=".28" x2=".85" y2=".98">
          <stop stopColor="#94f4ff" stopOpacity=".88" />
          <stop offset=".37" stopColor="#47adff" stopOpacity=".36" />
          <stop offset=".7" stopColor="#5861ec" stopOpacity=".28" />
          <stop offset="1" stopColor="#ad8bff" stopOpacity=".7" />
        </linearGradient>
        <linearGradient id={`${id}-edge`} x2=".2" y2="1">
          <stop stopColor="#e2fcff" />
          <stop offset=".45" stopColor="#64caff" />
          <stop offset="1" stopColor="#8a72ff" />
        </linearGradient>
        <linearGradient id={`${id}-side`} x1="1" y1="0" x2="0" y2="1">
          <stop stopColor="#9ff6ff" />
          <stop offset=".52" stopColor="#487bff" stopOpacity=".65" />
          <stop offset=".54" stopColor="#9eafff" stopOpacity=".89" />
          <stop offset="1" stopColor="#713ae2" />
        </linearGradient>
        <clipPath id={`${id}-face`}><path d="M5 66 37 11 69 66Z" /></clipPath>
      </defs>
      <path d="M5 66 16 60 48 5 37 11Z" fill="#79daff" opacity=".35" />
      <path d="M37 11 48 5 80 60 69 66Z" fill={`url(#${id}-side)`} stroke={`url(#${id}-edge)`} />
      <path d="M5 66 16 60H80L69 66Z" fill="#7073f8" opacity=".62" />
      <path d="M5 66 37 11 69 66Z" fill={`url(#${id}-glass)`} stroke={`url(#${id}-edge)`} strokeWidth="1.8" />
      <path d="M5 66 37 11 32 32 16 60Z" fill="#b6f6ff" opacity=".5" />
      <path d="M37 11 69 66 58 60Z" fill="#ddeaff" opacity=".36" />
      <path d="M16 60H58L69 66Z" fill="#c6ceff" opacity=".48" />
      <path d="M6 65 37 11 48 5M38 12 51 34M15 60H44" stroke="white" opacity=".74" />
      <path className="pv-facet" d="M5 66 37 11 69 66Z" />
      <g clipPath={`url(#${id}-face)`}>
        <path className="pv-sheen" d="M-34 66 -10 10H1L-23 66Z" fill="white" opacity="0" />
      </g>
      <path className="pv-monogram" transform="translate(37 46) scale(.14) skewX(-5) translate(-128 -128)"
        d="M54 78 80 172C83 182 95 182 99 172L123 110C125 104 131 104 133 110L157 172C161 182 173 182 176 172L202 78" strokeWidth="26" />
    </svg>
  );
}

// Mirror only the optical path on replies, never the W on the front facet.
export function Refraction({ blocked }: { blocked: boolean }) {
  return (
    <svg className="pv-refraction" viewBox="0 0 240 64" preserveAspectRatio="none" aria-hidden="true">
      <path className="pv-incident" d="M0 32H110" pathLength="1" />
      {blocked ? (
        <path className="pv-block" d="M65 24 81 40M81 24 65 40" />
      ) : (
        <g className="pv-rays">
          <path d="M132 32 178 12 240 32" stroke="var(--pv-cyan)" pathLength="1" />
          <path d="M132 32H240" stroke="var(--pv-blue)" pathLength="1" />
          <path d="M132 32 178 52 240 32" stroke="var(--pv-violet)" pathLength="1" />
        </g>
      )}
    </svg>
  );
}
