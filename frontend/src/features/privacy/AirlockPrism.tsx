import { useId } from "react";

export function AirlockPrism() {
  const id = useId();
  return (
    <svg className="pv-prism" viewBox="0 0 84 76" aria-hidden="true">
      <defs>
        <linearGradient id={`${id}-glass`} x1=".08" y1=".4" x2=".91" y2=".8">
          <stop stopColor="var(--glass-ice)" />
          <stop offset=".42" stopColor="var(--glass-face)" />
          <stop offset=".75" stopColor="var(--glass-face)" stopOpacity=".86" />
          <stop offset="1" stopColor="var(--glass-lilac)" />
        </linearGradient>
        <linearGradient id={`${id}-edge`} x1=".08" y1=".12" x2=".82" y2="1">
          <stop stopColor="var(--beam-cyan)" />
          <stop offset=".55" stopColor="var(--beam-blue)" />
          <stop offset="1" stopColor="var(--beam-violet)" />
        </linearGradient>
        <linearGradient id={`${id}-side`} x1=".9" y1=".2" x2=".22" y2=".88">
          <stop stopColor="var(--beam-blue)" />
          <stop offset=".44" stopColor="var(--glass-ice)" />
          <stop offset=".46" stopColor="var(--glass-lilac)" />
          <stop offset=".85" stopColor="var(--beam-violet)" />
        </linearGradient>
        <linearGradient id={`${id}-mark`} x2=".3" y2="1">
          <stop stopColor="var(--mark-top)" />
          <stop offset="1" stopColor="var(--mark-base)" />
        </linearGradient>
        <clipPath id={`${id}-face`}><path d="M5 66 37 11 69 66Z" /></clipPath>
      </defs>
      <path d="M37 11 48 5 80 60 69 66Z" fill={`url(#${id}-side)`} stroke={`url(#${id}-edge)`} />
      <path d="M37 11 48 5 67 38Z" fill="white" opacity=".38" />
      <path d="M5 66 37 11 69 66Z" fill={`url(#${id}-glass)`} stroke={`url(#${id}-edge)`} strokeWidth="1.4" />
      <path d="M5 66 37 11 37 23 16 60Z" fill="white" opacity=".7" />
      <path d="M37 11 69 66 58 60 37 23Z" fill="var(--beam-blue)" opacity=".24" />
      <path d="M5 66 16 60H58L69 66Z" fill={`url(#${id}-edge)`} opacity=".53" />
      <path d="M16 60 37 23 58 60ZM37 11 48 5M69 66 80 60" stroke="white" opacity=".76" />
      <path className="pv-facet" d="M5 66 37 11 69 66Z" />
      <g clipPath={`url(#${id}-face)`}>
        <path className="pv-sheen" d="M-40 66 -14 10H1L-25 66Z M-21 66 5 10H8L-18 66Z" fill="white" opacity="0" />
        <path className="pv-scan" d="M5 0H69" stroke="white" strokeWidth="2" opacity="0" />
      </g>
      <path className="pv-rim" d="M5 66 37 11 69 66Z" pathLength="180" stroke="white" strokeWidth="2" opacity="0" />
      <path stroke={`url(#${id}-mark)`} transform="translate(37 46) scale(.14) skewX(-5) translate(-128 -128)"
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
          <path d="M132 32 178 12 240 32" stroke="var(--beam-cyan)" pathLength="1" />
          <path d="M132 32H240" stroke="var(--beam-blue)" pathLength="1" />
          <path d="M132 32 178 52 240 32" stroke="var(--beam-violet)" pathLength="1" />
        </g>
      )}
    </svg>
  );
}
