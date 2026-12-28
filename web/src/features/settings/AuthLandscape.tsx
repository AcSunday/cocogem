import { memo } from "react";
import ui from "../../styles/auth.module.css";

/** Decorative panorama. Both skies share the same terrain and follow the document theme. */
export const AuthLandscape = memo(function AuthLandscape() {
  return (
    <svg
      className={ui.landscape}
      viewBox="0 0 440 168"
      aria-hidden="true"
      focusable="false"
    >
      <defs>
        <linearGradient id="auth-sky" x2="0" y2="1">
          <stop stopColor="var(--zenith)" />
          <stop offset=".56" stopColor="var(--sky)" />
          <stop offset="1" stopColor="var(--horizon)" />
        </linearGradient>
        <linearGradient id="auth-water" x2=".1" y2="1">
          <stop stopColor="var(--water)" />
          <stop offset="1" stopColor="var(--ridge)" />
        </linearGradient>
        <radialGradient id="auth-halo">
          <stop stopColor="var(--glow)" stopOpacity=".65" />
          <stop offset="1" stopColor="var(--glow)" stopOpacity="0" />
        </radialGradient>
        <linearGradient id="auth-aurora" x2=".25" y2="1">
          <stop stopColor="#41e6ca" stopOpacity="0" />
          <stop offset=".78" stopColor="#41e6ca" stopOpacity=".23" />
          <stop offset="1" stopColor="#98ffca" stopOpacity="0" />
        </linearGradient>
        <path
          id="auth-star"
          d="M0-4Q.45-.5 3.5 0Q.45.4 0 4Q-.45.4-3.5 0Q-.45-.5 0-4"
        />
        <path
          id="auth-fir"
          d="M0 0-4 11h2l-5 10h3l-6 11h9v4h2v-4h9L4 21h3L2 11h2Z"
        />
        <g id="auth-cat">
          <path d="M-16 0c-3-3-1-13 2-18l5-12c-5-3-7-7-6-13l1-11 9 6q5-1 10 0l9-6 1 11c1 6-1 10-6 13l5 12C17-13 19-3 16 0Z" />
          <path
            d="M5-48l9-6 1 11c1 6-1 10-6 13l5 12c2 4 3 8 3 11"
            fill="none"
            stroke="var(--rim)"
            strokeWidth="1.2"
          />
          <path d="M-12-30q12 4 22-1l1 3q-11 6-24 1Z" fill="currentColor" />
        </g>
      </defs>
      <path fill="url(#auth-sky)" d="M0 0h440v124H0z" />
      <circle cx="313" cy="56" r="83" fill="url(#auth-halo)" />
      <g className={ui.night}>
        <path
          fill="url(#auth-aurora)"
          d="M-60 34Q45 107 229 31T466-10L450 5Q375-12 240 62T-25 96Z"
        />
        <path
          fill="url(#auth-aurora)"
          d="M53 102C167 112 236 32 302 15Q239 47 224 70T80 112Z"
        />
        <path
          d="M316 40a16 16 0 1 0 12 24 16.5 16.5 0 0 1-12-24Z"
          fill="#fff6d3"
        />
        <g fill="#f0fcff">
          <use href="#auth-star" x="68" y="73" />
          <use href="#auth-star" x="225" y="25" />
          <use href="#auth-star" x="388" y="48" />
          <use href="#auth-star" x="269" y="77" />
          <path
            stroke="#e3faff"
            strokeWidth="1.7"
            strokeLinecap="round"
            d="M17 58h0m27 35h0m43-79h0m21 41h0m24 21h0m17-51h0m15 23h0m37-38h0m-1 56h0m39-19h0m19-29h0m17 35h0m27-43h0m-69 70h0m99-55h0m21 45h0m17-53h0m35 13h0m17 27h0m-27 17h0m-45-32h0"
          />
          <path d="m176 58 39-18-37 20Z" opacity=".48" />
          <circle cx="177" cy="59" r="1.5" />
        </g>
      </g>
      <g className={ui.day}>
        <circle cx="313" cy="56" r="19" fill="#fff9da" />
        <path
          fill="#fffcf3"
          opacity=".76"
          d="M0 66h101l-17-3q-3-7-15-5C64 42 37 45 34 56q-18-2-19 6L0 64Zm258 9h117l-28-3q-6-7-25-3-9-4-22 2Zm94-35h88V26q-12-7-24 3-21-4-29 7Z"
        />
        <path
          fill="none"
          stroke="var(--ridge)"
          strokeWidth="1.4"
          strokeLinecap="round"
          d="M179 65q4-1 7 3 1-5 6-6m9-5q4 0 6 3 1-4 5-5m-7 18q3-1 5 2 1-3 4-4"
        />
      </g>
      <path
        fill="var(--peaks)"
        d="m0 75 52 14 24-5 23 8 20-6 34 11 36-15 19 6 18-7 50 20 26-7 29 7 44-19 65-21v65H0Z"
      />
      <path
        fill="var(--hills)"
        d="m0 90 48-12 37 24 27-7 22 10 41-13 23 8 23-4 44 17 30-4 24 3 43-16 78-10v43H0Z"
      />
      <path fill="url(#auth-water)" d="M0 116h440v52H0Z" />
      <path
        fill="none"
        stroke="var(--rim)"
        opacity=".86"
        strokeLinecap="round"
        d="M260 121h45m4 0h7m-19 4h33m-23 4h9m-15 3h16m-34 3h19m8 0h16m-27 4h14m-3 4h18m-26 5h14m-9 6h4m-82-17h27m-55-9h9m114 11h12m-158 5h31"
      />
      <g fill="var(--ridge)">
        <path d="M0 88q65 2 137 20l92 13-32 3H0Zm440-7-38 9-46 16-28 4-30 7 42 4h100Z" />
        <g transform="translate(369 79)">
          <path d="M-22 26V14h38v12zM-22 13a19 19 0 0 1 38 0Z" />
          <path
            d="M-10-4a18 18 0 0 0-12 17h8q0-12 5-17m7-2q6 4 7 19h4Q7-2-2-6"
            fill="var(--peaks)"
          />
          <path d="m3 4 16-13 3 4-16 13Z" />
          <path d="M-24 13h42" stroke="var(--rim)" strokeWidth="1.4" />
          <path
            d="M-16 17h3v5h-3zm7 0h3v5h-3zm7 0h3v5h-3zM5 17h3v5H5z"
            fill="#ffe2a1"
          />
        </g>
        <use href="#auth-fir" transform="translate(412 62) scale(.85)" />
        <use href="#auth-fir" transform="translate(399 76) scale(.65)" />
        <use href="#auth-fir" transform="translate(344 90) scale(.5)" />
      </g>
      <g fill="var(--shore)">
        <path d="m440 94-48 15-19 14-38 7 105 3ZM0 85l51 21 60 13 53 10 28 5-31 3H0Z" />
        <use href="#auth-fir" transform="translate(432 47) scale(1.6)" />
        <use href="#auth-fir" transform="translate(405 88) scale(.7)" />
        <use href="#auth-fir" transform="translate(54 87) scale(.9)" />
        <use href="#auth-fir" transform="translate(26 66) scale(1.6)" />
      </g>
      <g fill="var(--ledge)">
        <path d="M0 127q23 5 46 8l93 6q26 1 46 8l42 4 30 15H0Zm342 41q21-16 59-20l39-11v31Z" />
        <use href="#auth-fir" transform="translate(2 82) scale(1.8)" />
        <use href="#auth-fir" transform="translate(422 108) scale(1.2)" />
        <use href="#auth-fir" transform="translate(397 130) scale(.65)" />
        <g color="#f38669">
          <use href="#auth-cat" transform="translate(111 142) scale(1.12)" />
          <path d="M98 110c-7 1-10 8-22 4 7 10 14 2 24-1Z" fill="#f38669" />
        </g>
        <g color="#6cdac4">
          <use href="#auth-cat" transform="translate(142 145) scale(.81)" />
        </g>
        <path
          d="M97 138c-20 2-20-20-38-12m92 17c17 5 22-14 31-9"
          stroke="var(--ledge)"
          strokeWidth="5.5"
          fill="none"
          strokeLinecap="round"
        />
      </g>
    </svg>
  );
});
