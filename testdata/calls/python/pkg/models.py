class Item:
    def save(self):
        self.archive()

    def archive(self): ...

    def common(self): ...


class A:
    def common(self): ...


class B:
    def common(self): ...


class C:
    def common(self): ...
