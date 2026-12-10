// clsx 2.x (MIT, Luke Edwards): the class-name joiner upstream components use.
function toVal(mix) {
  let str = "";
  if (typeof mix === "string" || typeof mix === "number") {
    str += mix;
  } else if (typeof mix === "object" && mix) {
    if (Array.isArray(mix)) {
      for (const m of mix) {
        const y = m && toVal(m);
        if (y) (str && (str += " "), (str += y));
      }
    } else {
      for (const k in mix) if (mix[k]) (str && (str += " "), (str += k));
    }
  }
  return str;
}

export function clsx(...args) {
  let str = "";
  for (const a of args) {
    const x = a && toVal(a);
    if (x) (str && (str += " "), (str += x));
  }
  return str;
}

export default clsx;
