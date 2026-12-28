export function helper() {}

export default function () { helper(); }

export class Service {
  constructor(private name: string) {}
  stop() {}
  onlyOne() {}
}

export const limits = {
  check() { return this.max(); },
  max() { return 1; },
};
