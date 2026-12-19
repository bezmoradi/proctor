/* eslint-disable */
// eslint-disable-next-line no-console
console.log("start");
// @ts-ignore
const a: number = "x";
// @ts-expect-error the type is wrong on purpose
const b: string = 1;
// biome-ignore lint/style/useConst: reassigned later
let c = 1;
const eslintDisabled = "eslint-disabled";
