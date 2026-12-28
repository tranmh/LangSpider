const tools = require("./tools");
const { trim } = require("./tools");

function Animal(name) { this.name = name; }
Animal.prototype.speak = function () { return this.sound(); };
Animal.prototype.sound = function () {};

function main(x) {
  tools.trim("a");
  trim("b");
  new Animal("c").speak();
  x.apply1();
  x.get("k");
}

module.exports = main;
main();
