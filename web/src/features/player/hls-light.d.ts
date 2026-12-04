// hls.js ships its light build (no alternate audio, subtitles or DRM, none
// of which the player uses) without type declarations of its own; it has
// the same API as the full build.
declare module "hls.js/light" {
  export * from "hls.js";
  export { default } from "hls.js";
}
