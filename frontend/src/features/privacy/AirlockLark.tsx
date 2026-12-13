import { useId } from "react";

// The shoulder stays on the body. Only the feather contours change on the downstroke.
const nearWing = [
  "M130 114C139 62 80 29 24 9C39 40 55 54 76 68C59 63 46 56 32 47C39 68 60 87 78 92C67 93 55 90 46 87C63 120 107 129 130 114Z",
  "M131.5 110C125 71 64 65 4 72C24 89 49 93 71 94C52 98 34 97 16 95C31 112 57 117 77 113C65 119 54 121 42 121C68 141 110 135 131.5 110Z",
  "M133 106C108 71 60 117 19 158C46 153 62 143 79 130C67 146 56 156 45 168C67 166 90 151 100 138C96 152 87 164 79 174C108 165 133 133 133 106Z",
];
const farWing = [
  "M112 105C129 72 127 39 109 9C153 27 163 57 151 91Z",
  "M112 105C128 73 110 58 75 34C119 34 151 55 151 91Z",
  "M112 105C106 94 82 86 58 91C101 62 135 66 151 91Z",
];
const wingEdge = [
  "M130 114C103 120 65 109 46 87C63 120 107 129 130 114Z",
  "M131.5 110C103.5 126 70 130 42 121C68 141 110 135 131.5 110Z",
  "M133 106C124 124 110 154 79 174C108 165 133 133 133 106Z",
];

function Wing({ poses, fill }: { poses: string[]; fill: string }) {
  return (
    <path d={poses[0]} fill={fill}>
      <animate attributeName="d" dur="0.36s" repeatCount="indefinite" calcMode="spline"
        keyTimes="0;.25;.5;.75;1" keySplines=".42 0 .75 .5;.25 .5 .58 1;.42 0 .75 .5;.25 .5 .58 1"
        values={[...poses, poses[1], poses[0]].join(";")} />
    </path>
  );
}

export function AirlockLark({ flying }: { flying: boolean }) {
  const id = useId();
  return (
    <svg className="pv-lark" viewBox="0 0 240 180" aria-hidden="true">
      <defs>
        <linearGradient id={`${id}-wing`} x1=".18" y1="0" x2=".88" y2=".88">
          <stop stopColor="#4fd2ff" /><stop offset=".52" stopColor="#2188ff" /><stop offset="1" stopColor="#1a40d6" />
        </linearGradient>
        <linearGradient id={`${id}-body`} x1=".35" y1="0" x2=".65" y2="1">
          <stop stopColor="#289eff" /><stop offset=".64" stopColor="#2159ed" /><stop offset="1" stopColor="#1a35ae" />
        </linearGradient>
        <linearGradient id={`${id}-beak`} x1="0" x2=".5" y2="1">
          <stop stopColor="#ffda57" /><stop offset="1" stopColor="#ff952a" />
        </linearGradient>
      </defs>
      {flying ? (
        <>
          <Wing poses={farWing} fill={`url(#${id}-body)`} />
          <path fill="#15369f" d="M124 112C85 135 72 151 21 167C39 152 50 142 59 130C42 129 23 125 4 116C41 118 71 110 101 95Z" />
          <path fill={`url(#${id}-body)`} d="M63 133C81 120 97 105 126 72C142 53 154 42 176 42C197 42 211 55 211 75L201 80C192 120 162 145 117 142C89 140 84 133 63 133Z" />
          <path fill="white" d="M85 135C153 125 139 69 201 79C193 117 162 145 117 142Q99 140 85 135Z" />
          <path fill="#15369f" d="M82 135C151 151 181 108 201 80C192 120 162 145 117 142Q100 140 82 135Z" />
          <path fill={`url(#${id}-beak)`} d="M200 73L235 65Q238 65 236 68L203 86L193 80Z" />
          <path fill="none" stroke="white" strokeWidth="7.5" strokeLinecap="round" strokeLinejoin="round" d="M169 57L181 62L173 72" />
          <Wing poses={nearWing} fill={`url(#${id}-wing)`} />
          <Wing poses={wingEdge} fill="#1654d8" />
        </>
      ) : (
        <>
          <path className="pv-feet" d="M116 139v22h-12m43-22v22h12" fill="none" stroke="#f5ab38" strokeWidth="7" strokeLinecap="round" />
          <g className="pv-roost">
            <path className="pv-tail" fill="#15369f" d="M102 126Q57 160 9 150L40 134 16 126Q54 127 85 99Z" />
            <path fill={`url(#${id}-body)`} d="M52 125C104 106 90 20 157 20 190 20 209 41 209 70L196 76C196 134 158 161 106 147Q72 140 52 125Z" />
            <path fill="white" d="M96 143C143 131 132 64 196 76 196 134 158 161 106 147Z" />
            <path fill={`url(#${id}-beak)`} d="M197 67 233 61Q237 62 233 65L199 81 190 75Z" />
            <path className="pv-eye" fill="none" stroke="white" strokeWidth="8" strokeLinecap="round" strokeLinejoin="round" d="M164 41 177 48 167 57" />
            <g className="pv-folded-wing">
              <path fill={`url(#${id}-wing)`} d="M145 92C139 66 106 67 82 92Q62 113 33 116L57 124 44 129C75 143 136 135 145 92Z" />
              <path fill="#1654d8" d="M44 129Q109 135 145 92C136 135 75 143 44 129Z" />
            </g>
          </g>
        </>
      )}
    </svg>
  );
}
