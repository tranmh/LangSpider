from .models import Item


class Service:
    def __init__(self):
        Item()

    def stop(self): ...

    @staticmethod
    def build():
        return Service()

    @classmethod
    def create(cls):
        return cls.build()


def make() -> Service:
    return Service()
