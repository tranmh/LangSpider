function Widget() {}
Widget.prototype.fold = function () {};
function Special(base) { this.fold = 1; }
Special.prototype.draw = function (Base) { Base.prototype.draw.call(this); };
