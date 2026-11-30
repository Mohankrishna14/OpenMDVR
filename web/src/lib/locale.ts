// The whole app is English (India) and shows times in India Standard Time.
// Every Date/Number "toLocale*" call that does not name its own locale or time
// zone gets these defaults, whatever the browser or computer is set to.
export const APP_LOCALE = "en-IN";
export const APP_TIME_ZONE = "Asia/Kolkata";

function hasLocale(l: unknown): boolean {
  return l !== undefined && !(Array.isArray(l) && l.length === 0);
}

function patchDate(name: "toLocaleString" | "toLocaleDateString" | "toLocaleTimeString") {
  const orig = Date.prototype[name] as (l?: Intl.LocalesArgument, o?: Intl.DateTimeFormatOptions) => string;
  Date.prototype[name] = function (this: Date, locales?: Intl.LocalesArgument, options?: Intl.DateTimeFormatOptions) {
    return orig.call(this, hasLocale(locales) ? locales : APP_LOCALE, { timeZone: APP_TIME_ZONE, ...options });
  };
}

patchDate("toLocaleString");
patchDate("toLocaleDateString");
patchDate("toLocaleTimeString");

const origNum = Number.prototype.toLocaleString;
Number.prototype.toLocaleString = function (this: number, locales?: Intl.LocalesArgument, options?: Intl.NumberFormatOptions) {
  return origNum.call(this, hasLocale(locales) ? locales : APP_LOCALE, options);
};
