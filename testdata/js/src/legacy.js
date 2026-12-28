const fs = require("fs");
const { b, c: d } = require("./b");
const deep = require("./util/alias").alias;
require(fs);
notRequire("./a");
if (b) { require("./dup") }
