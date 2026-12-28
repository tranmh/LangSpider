import makeDefault, { helper as aid, Service, limits } from "./lib";
import * as lib from "./lib";
import { deep } from "./barrel";
import { join } from "node:path";
import { load } from "missing-package";

class Child extends Service {
  private other = new Service("x");
  constructor() {
    super("child");
    this.start();
  }
  start() {
    this.stop(); // inherited
    super.stop();
    this.other.stop(); // type of a field
  }
}

export const run = async (s: Service, any1) => {
  aid();
  lib.helper();
  makeDefault();
  deep();
  s.stop();
  limits.check();
  any1.onlyOne();
  any1.fetch();
  join("a", "b");
  load();
  [1].map(() => local());
};

function local() {
  const inner = () => local();
  return inner();
}

run(new Child(), null);
