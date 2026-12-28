#pragma once
#include <memory>
#define API __attribute__((visibility("default")))

namespace geo {

class API Shape {
 public:
  explicit Shape(int sides) : sides_(sides) {}
  virtual ~Shape() = default;
  virtual int area() const = 0;
  int sides() const { return sides_; }
  static Shape* parse(const char* text);

 private:
  int sides_;
};

class Square final : public Shape {
 public:
  Square(int a) : Shape(4), a_(a) {}
  int area() const override { return a_ * sides(); }

 private:
  int a_;
};

int total(const Shape& s);

template <class T> T twice(T t) { return t + t; }

}  // namespace geo
