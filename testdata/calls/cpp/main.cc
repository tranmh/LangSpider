#include "shape.h"
#include "util.h"
#include <vector>

struct Holder {
  std::unique_ptr<geo::Square> square;
  int run() { return square->area() + this->once(); }
  int once() { return 1; }
};

int main() {
  geo::Square s(2);
  Holder h;
  std::vector<int> v;
  v.push_back(1);
  auto p = std::make_unique<geo::Square>(3);
  p->sides();
  geo::Shape::parse("x");
  scale(2);
  auto f = [&] { return h.run(); };
  return geo::total(s) + geo::twice(2) + f() + util_sum(1, 2);
}
