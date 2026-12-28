#include "shape.h"

namespace geo {

namespace {
int unit() { return 1; }
}  // namespace

Shape* Shape::parse(const char* text) { return new Square(unit()); }

int total(const Shape& s) { return s.area() + s.sides(); }

}  // namespace geo
